package http

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
)

type ctxKey string

const ctxClaims ctxKey = "claims"

// ctxToken guarda o access token BRUTO da requisição. Existe por um motivo só:
// o bilhete do stream SSE devolve esse mesmo token num cookie httpOnly, e o
// handler strict do contrato não enxerga cabeçalhos que o contrato não declara.
const ctxToken ctxKey = "token"

// Prazo e teto dos uploads: três anexos de 16 MB são até 48 MB, e o
// ReadTimeout de 30 s do servidor pediria mais de 13 Mbps de quem envia.
const (
	prazoDeUpload     = 3 * time.Minute
	corpoMaximoUpload = 64 << 20
)

// PrazoDeUpload estende o prazo de leitura do POST multipart — anexos, nota de
// voz, mídia de produto, planilha — e põe um teto no corpo. O prazo do
// servidor inteiro continua curto: só quem sobe arquivo, e já autenticado,
// ganha tempo para subir. Por isso este middleware fica DENTRO do Autenticar:
// requisição anônima não segura conexão por três minutos.
func PrazoDeUpload(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(prazoDeUpload))
			r.Body = http.MaxBytesReader(w, r.Body, corpoMaximoUpload)
		}
		next.ServeHTTP(w, r)
	})
}

// RequestID atribui um id a cada request e o propaga no contexto e no header.
// É o fio que costura os logs de um request só.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(telemetry.WithRequestID(r.Context(), id)))
	})
}

// Logger registra uma linha por request concluído.
func Logger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// O health check bate a cada poucos segundos e não informa nada.
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}

			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)

			level := slog.LevelInfo
			if ww.Status() >= 500 {
				level = slog.LevelError
			}

			log.LogAttrs(r.Context(), level, "request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", ww.Status()),
				slog.Int("bytes", ww.BytesWritten()),
				slog.Duration("took", time.Since(start)),
			)
		})
	}
}

// Recover transforma um panic em 500 sem derrubar o processo.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func(ctx context.Context) {
				if rec := recover(); rec != nil {
					log.ErrorContext(ctx, "panic no handler",
						slog.Any("panic", rec),
						slog.String("path", r.URL.Path),
						slog.String("stack", string(debug.Stack())),
					)
					EscreverJSON(w, http.StatusInternalServerError, Erro{
						Error: "Algo falhou do nosso lado. Tente de novo em instantes.",
						Code:  "internal_error",
					})
				}
			}(r.Context())
			next.ServeHTTP(w, r)
		})
	}
}

// Autenticar exige um access token válido — ou uma chave de API — e coloca as
// claims no contexto.
func Autenticar(issuer *auth.Issuer, log *slog.Logger, publicas []string, chaves AutenticadorDeChave) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ehPublica(r.URL.Path, publicas) {
				next.ServeHTTP(w, r)
				return
			}

			token, ok := bearerToken(r)
			if !ok {
				EscreverErro(w, r, log, Unauthorized("Faça login para continuar."))
				return
			}
			if strings.HasPrefix(token, prefixoDaChave) {
				autenticarComChave(w, r, next, log, chaves, token)
				return
			}

			claims, err := issuer.Parse(token)
			if err != nil {
				// A distinção importa: o cliente renova no expirado e desloga no
				// inválido. O v1 já faz esse fluxo — aqui ele fica explícito.
				msg := "Sessão inválida. Faça login novamente."
				code := "unauthorized"
				if errors.Is(err, auth.ErrTokenExpirado) {
					msg = "Sessão expirada."
					code = "token_expired"
				}
				EscreverErro(w, r, log, &ErroAPI{Status: http.StatusUnauthorized, Code: code, Msg: msg})
				return
			}

			ctx := context.WithValue(r.Context(), ctxClaims, claims)
			ctx = context.WithValue(ctx, ctxToken, token)
			ctx = telemetry.WithUserID(ctx, claims.UserID.String())
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ClaimsDo devolve as claims do usuário autenticado.
func ClaimsDo(ctx context.Context) (*auth.Claims, bool) {
	c, ok := ctx.Value(ctxClaims).(*auth.Claims)
	return c, ok
}

// TokenDo devolve o access token bruto da requisição autenticada.
func TokenDo(ctx context.Context) (string, bool) {
	t, ok := ctx.Value(ctxToken).(string)
	return t, ok && t != ""
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	parts := strings.SplitN(h, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

const ctxOrigem ctxKey = "origem"

type origem struct{ ip, userAgent string }

// Origem guarda o IP e o user agent do request no contexto.
//
// Eles vão parar no refresh token: é o que permite listar as sessões ativas para
// o usuário e investigar de onde veio um acesso indevido.
func Origem(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := origem{ip: ipDoCliente(r), userAgent: r.UserAgent()}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxOrigem, o)))
	})
}

// OrigemDo devolve o IP e o user agent registrados pelo middleware.
func OrigemDo(ctx context.Context) (ip, userAgent string) {
	o, _ := ctx.Value(ctxOrigem).(origem)
	return o.ip, o.userAgent
}

// ipDoCliente resolve o endereço real atrás do balanceador.
//
// O ALB põe o IP de origem como PRIMEIRO valor de X-Forwarded-For e vai
// anexando os proxies seguintes. Pegar o último daria o IP do próprio ALB.
func ipDoCliente(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ehPublica diz se a rota dispensa autenticação.
func ehPublica(caminho string, publicas []string) bool {
	for _, p := range publicas {
		if caminho == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(caminho, p)) {
			return true
		}
	}
	return false
}
