// Package http monta o servidor HTTP da API.
package http

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/redis"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// Deps são as dependências que os handlers recebem.
type Deps struct {
	Cfg    *config.Config
	Log    *slog.Logger
	DB     *pgxpool.Pool
	Redis  *redis.Client
	Issuer *auth.Issuer

	// API é a implementação do contrato. Fica opcional para que o servidor
	// suba só com /healthz e /readyz nos testes de infraestrutura.
	API gen.StrictServerInterface

	// Eventos é o hub de tempo real. O stream não passa pelo handler strict do
	// contrato (que não dá acesso ao ResponseWriter), então a rota é servida
	// por um interceptador aqui no router. Nil desliga o tempo real.
	Eventos *sse.Hub
	// AutorizarConta confere que o usuário do stream enxerga a conta — a mesma
	// regra dos handlers, injetada para o transport não importar o domínio.
	AutorizarConta func(ctx context.Context, usuarioID, contaID uuid.UUID) error
	// AutenticarChave valida as chaves de API (Bearer kh_…). Nulo: a
	// instalação só aceita o login do painel.
	AutenticarChave AutenticadorDeChave
}

// rotasPublicas são as que não exigem token. Tudo que não estiver aqui exige.
//
// A lista é de prefixos e o padrão é fechado de propósito: esquecer de proteger
// uma rota nova precisa ser impossível, e esquecer de liberar uma rota pública
// aparece no primeiro teste.
var rotasPublicas = []string{
	"/auth/login",
	"/auth/signup",
	"/auth/refresh",
	"/auth/forgot-password",
	"/auth/reset-password",
	"/webhooks/",
	// O retorno do OAuth do Instagram: é a Meta que manda o navegador para cá,
	// sem o token do painel. Quem o protege é o state assinado.
	"/oauth/",
	"/healthz",
	"/readyz",
}

// semSufixoDeTipo corta o que o uazapi pendura depois do id da conta no
// caminho do webhook. Só age no prefixo do webhook de WhatsApp e só quando há
// algo depois do id — qualquer outra rota passa intacta.
func semSufixoDeTipo(caminho string) string {
	const prefixo = "/webhooks/whatsapp/"
	if !strings.HasPrefix(caminho, prefixo) {
		return caminho
	}
	resto := caminho[len(prefixo):]
	corte := strings.IndexByte(resto, '/')
	if corte < 0 {
		return caminho
	}
	return prefixo + resto[:corte]
}

// NewRouter monta a árvore de rotas.
//
// A API real vem do contrato: `make gen-go` gera os handlers a partir de
// api/openapi.yaml e eles são montados no bloco marcado abaixo. O que fica
// aqui é o que não pertence ao contrato — saúde, CORS, e os middlewares.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()

	// O ALB roteia a v2 sob /api/* no mesmo domínio do v1 (que usa os caminhos
	// na raiz) — e o ALB não remove prefixo. A API tira o /api sozinha, igual ao
	// que o proxy do vite e o nginx fariam: os dois mundos convivem no domínio.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/api/") {
				req.URL.Path = strings.TrimPrefix(req.URL.Path, "/api")
			}
			next.ServeHTTP(w, req)
		})
	})
	// O uazapi pode acrescentar o tipo do evento ao fim da URL do webhook
	// (opções addUrlEvents / addUrlTypesMessages). Quando isso acontece, ele
	// posta em .../webhooks/whatsapp/<conta>/messages/text e a API responde 404
	// — mensagem do lead perdida em silêncio, sem nada no painel.
	//
	// Nós desligamos essas opções ao registrar, mas o registro pode ter sido
	// feito à mão, ou por outro sistema, ou reativado por quem administra o
	// servidor uazapi. O corpo é idêntico e a conta está no caminho, então
	// aceitar o sufixo não perde nada e evita perder mensagem de cliente.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			req.URL.Path = semSufixoDeTipo(req.URL.Path)
			next.ServeHTTP(w, req)
		})
	})
	r.Use(RequestID)
	r.Use(Recover(d.Log))
	r.Use(Logger(d.Log))
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   d.Cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Authorization", "Content-Type", "X-Request-Id"},
		ExposedHeaders:   []string{"X-Request-Id"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Tempo real: o stream SSE é servido por interceptação, antes do roteamento
	// — o handler strict do contrato não streama, e registrar o mesmo pattern
	// duas vezes no chi é pedir conflito. Ver sse_rota.go.
	r.Use(func(next http.Handler) http.Handler { return interceptarStream(d, next) })

	// Saúde. O healthz responde se o processo está vivo (é o que o ALB checa);
	// o readyz responde se ele consegue trabalhar. Separar os dois evita que o
	// balanceador tire da rotação uma task que só está esperando o banco voltar.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		EscreverJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		checks := map[string]string{"postgres": "ok", "redis": "ok"}
		status := http.StatusOK

		if err := d.DB.Ping(ctx); err != nil {
			checks["postgres"] = "erro: " + err.Error()
			status = http.StatusServiceUnavailable
		}
		if d.Redis == nil {
			checks["redis"] = "desligado"
		} else if err := d.Redis.Ping(ctx).Err(); err != nil {
			checks["redis"] = "erro: " + err.Error()
			status = http.StatusServiceUnavailable
		}

		EscreverJSON(w, status, checks)
	})

	// As rotas do contrato. O handler gerado faz o binding e a serialização;
	// o que chega no domínio é (ctx, request) e o que volta é (response, error).
	//
	// Os dois handlers de erro abaixo existem para que uma falha de binding ou
	// um erro devolvido pelo handler saiam no MESMO formato JSON do resto da
	// API. Sem eles, o gerador responde texto puro, e o cliente TypeScript —
	// que é gerado do mesmo contrato — não sabe ler.
	if d.API != nil {
		// Sem a lista, nenhuma operação aceita chave: o erro fecha a porta em
		// vez de abri-la, e o painel segue funcionando com login.
		comChave, err := OperacoesComChave()
		if err != nil {
			d.Log.Error("chaves de API desligadas: contrato embutido ilegível", slog.Any("err", err))
			comChave = map[string]bool{}
		}
		gen.HandlerWithOptions(
			gen.NewStrictHandlerWithOptions(d.API, []gen.StrictMiddlewareFunc{RestringirChave(comChave)}, gen.StrictHTTPServerOptions{
				RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
					EscreverErro(w, r, d.Log, BadRequest("Não consegui ler os dados enviados. Confira os campos e tente de novo."))
				},
				ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
					EscreverErro(w, r, d.Log, err)
				},
			}),
			gen.ChiServerOptions{
				BaseRouter: r,
				// A lista vai de dentro para fora: o primeiro é o que roda por
				// último, colado no handler.
				Middlewares: []gen.MiddlewareFunc{
					Origem,
					// Dentro do Autenticar: só quem já se identificou ganha o
					// prazo longo de upload.
					PrazoDeUpload,
					Autenticar(d.Issuer, d.Log, rotasPublicas, d.AutenticarChave),
					// Webhooks de provedor não têm JWT; a autenticação deles é a
					// assinatura HMAC do corpo bruto, conferida antes do binding.
					ValidarWebhook(d.Cfg.WebhookSecret, d.Log),
					// Depois do HMAC: o form-encoded do Kommo vira JSON, senão o
					// binding do contrato (map, não struct) recusa com 400 e o CRM
					// lê a URL como inválida ao assinar.
					NormalizarFormWebhook(d.Log),
					// O webhook do Instagram é assinado com o segredo do app de
					// cada conta: o handler confere, com o corpo bruto daqui.
					GuardarCorpoCru(d.Log),
				},
			},
		)
	}

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		EscreverErro(w, r, d.Log, NotFound("Recurso não encontrado."))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		EscreverErro(w, r, d.Log, &ErroAPI{
			Status: http.StatusMethodNotAllowed,
			Code:   "method_not_allowed",
			Msg:    "Método não permitido nesta rota.",
		})
	})

	return r
}

// NewServer configura o servidor com os timeouts que importam.
//
// O WriteTimeout fica generoso de propósito: o endpoint de eventos é um stream
// SSE que fica aberto por minutos. Um timeout de escrita curto derruba a conexão
// no meio e o cliente reconecta em loop.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       120 * time.Second,
	}
}
