package http

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// A rota do stream vive FORA do bloco gerado do contrato: o handler strict
// entrega (ctx, request) → (response, error) e serializa por conta própria —
// não há ResponseWriter para segurar aberto nem Flusher para pingar. O
// interceptador roda antes do roteamento, então não disputa o pattern com o
// stub gerado (que continua respondendo 501 se o hub estiver desligado).

// NomeCookieStream é o cookie httpOnly que autentica o EventSource — ele não
// envia cabeçalhos, então o Authorization: Bearer do resto da API não chega
// aqui. O cookie carrega o MESMO access token, com a mesma validade, restrito
// por Path ao prefixo de contas; quem o emite é POST /accounts/{id}/events/ticket.
const NomeCookieStream = "kh_stream"

// contaDoStream reconhece GET /accounts/{id}/events e devolve o id.
func contaDoStream(r *http.Request) (uuid.UUID, bool) {
	if r.Method != http.MethodGet {
		return uuid.Nil, false
	}
	resto, ok := strings.CutPrefix(r.URL.Path, "/accounts/")
	if !ok {
		return uuid.Nil, false
	}
	id, ok := strings.CutSuffix(resto, "/events")
	if !ok || strings.Contains(id, "/") {
		return uuid.Nil, false
	}
	conta, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, false
	}
	return conta, true
}

// interceptarStream serve o SSE quando a rota casa e o hub existe; todo o
// resto segue para o router normal. Autentica por bearer OU pelo cookie
// kh_stream — só nesta rota o cookie vale — e confere o acesso à conta antes
// de inscrever a conexão no hub.
func interceptarStream(d Deps, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conta, ok := contaDoStream(r)
		if !ok || d.Eventos == nil {
			next.ServeHTTP(w, r)
			return
		}

		token, ok := bearerToken(r)
		if !ok {
			if c, err := r.Cookie(NomeCookieStream); err == nil && c.Value != "" {
				token, ok = c.Value, true
			}
		}
		if !ok {
			EscreverErro(w, r, d.Log, Unauthorized("Faça login para continuar."))
			return
		}

		claims, err := d.Issuer.Parse(token)
		if err != nil {
			msg, code := "Sessão inválida. Faça login novamente.", "unauthorized"
			if errors.Is(err, auth.ErrTokenExpirado) {
				msg, code = "Sessão expirada.", "token_expired"
			}
			EscreverErro(w, r, d.Log, &ErroAPI{Status: http.StatusUnauthorized, Code: code, Msg: msg})
			return
		}

		// 404, não 403: não vazar a existência da conta — a mesma escolha de
		// autorizarConta nos handlers.
		if d.AutorizarConta == nil || d.AutorizarConta(r.Context(), claims.UserID, conta) != nil {
			EscreverErro(w, r, d.Log, NotFound("Recurso não encontrado."))
			return
		}

		d.Log.InfoContext(r.Context(), "stream de eventos aberto",
			slog.String("account_id", conta.String()), slog.String("user_id", claims.UserID.String()))
		d.Eventos.Handler(w, r, conta.String())
	})
}
