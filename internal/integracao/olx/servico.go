package olx

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/integracao/olx/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/olx/olxapi"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/migrador"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
)

//go:embed sql/*.sql
var arquivosDeMigracao embed.FS

// Destino é onde as migrations do serviço moram: o schema dele, com registro
// e cadeado próprios (ver a tabela de cadeados em docs/integracoes.md).
var Destino = migrador.Destino{Schema: "integracao_olx", Cadeado: 7364503}

// Migracoes devolve as migrations embutidas, em ordem.
func Migracoes() ([]migrador.Migracao, error) {
	sub, err := fs.Sub(arquivosDeMigracao, "sql")
	if err != nil {
		return nil, err
	}
	return migrador.Carregar(sub)
}

// Servico é o serviço da OLX montado.
type Servico struct {
	cfg    Config
	pool   *pgxpool.Pool
	olx    *olxapi.Cliente
	cofre  *crypto.Sealer
	nucleo *protocolo.Cliente
	log    *slog.Logger
	agora  func() time.Time

	// acordarEntrega encurta a espera do laço de entrega quando um evento
	// acabou de entrar na fila.
	acordarEntrega chan struct{}
}

// Opcao muda o serviço — nos testes, o cliente da OLX.
type Opcao func(*Servico)

// ComOLX troca o cliente da API da OLX.
func ComOLX(c *olxapi.Cliente) Opcao { return func(s *Servico) { s.olx = c } }

// Novo monta o serviço.
func Novo(cfg Config, pool *pgxpool.Pool, log *slog.Logger, opcoes ...Opcao) (*Servico, error) {
	chave, err := cfg.chave()
	if err != nil {
		return nil, err
	}
	cofre, err := crypto.NewSealer(chave)
	if err != nil {
		return nil, err
	}
	s := &Servico{
		cfg:            cfg,
		pool:           pool,
		olx:            olxapi.Novo(olxapi.ComBase(cfg.OLXAuth, cfg.OLXAPI)),
		cofre:          cofre,
		nucleo:         protocolo.NovoCliente(cfg.NucleoURL, []byte(cfg.SegredoNucleo), &http.Client{Timeout: 15 * time.Second}),
		log:            log,
		agora:          time.Now,
		acordarEntrega: make(chan struct{}, 1),
	}
	for _, o := range opcoes {
		o(s)
	}
	return s, nil
}

func (s *Servico) q() *banco.Queries { return banco.New(s.pool) }

// selar e abrir guardam segredos com o contexto no AAD: o mesmo texto selado
// para uma linha não abre em outra.
func (s *Servico) selar(claro, aad string) ([]byte, error) { return s.cofre.Seal([]byte(claro), aad) }

func (s *Servico) abrir(selado []byte, aad string) (string, error) {
	b, err := s.cofre.Open(selado, aad)
	return string(b), err
}

func aadDoApp(conta uuid.UUID) string      { return "app:" + conta.String() }
func aadDoAccess(conexao uuid.UUID) string { return "access:" + conexao.String() }

// O segredo das URLs e o token dos webhooks nascem antes da linha da conexão
// (vão no mesmo insert), então o AAD é o par conta e vendedor, não o id.
func aadDaURL(conta uuid.UUID, externo string) string { return "url:" + conta.String() + ":" + externo }
func aadDoToken(conta uuid.UUID, externo string) string {
	return "token:" + conta.String() + ":" + externo
}

// prefixoPublico é o caminho com que o proxy entrega as rotas públicas. O
// serviço atende com e sem ele: o Coolify pode ou não tirar o prefixo, e o
// teste local chama direto.
const prefixoPublico = "/integracao-olx"

// Os tipos de webhook, que também são o caminho de cada um.
const (
	webhookChat    = "chat"
	webhookLead    = "leads"
	webhookAnuncio = "anuncios"
)

// RotasPublicas são o que a OLX e o navegador alcançam.
func (s *Servico) RotasPublicas() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.saude)
	mux.HandleFunc("GET /oauth/retorno", s.retornoDaAutorizacao)
	mux.HandleFunc("POST /"+webhookChat+"/{segredo}", s.receber(webhookChat))
	mux.HandleFunc("POST /"+webhookLead+"/{segredo}", s.receber(webhookLead))
	mux.HandleFunc("POST /"+webhookAnuncio+"/{segredo}", s.receber(webhookAnuncio))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := strings.CutPrefix(r.URL.Path, prefixoPublico); ok && strings.HasPrefix(p, "/") {
			r.URL.Path = p
		}
		mux.ServeHTTP(w, r)
	})
}

// RotasInternas são o que o núcleo chama — todas assinadas.
func (s *Servico) RotasInternas() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+protocolo.RotaManifesto, func(w http.ResponseWriter, _ *http.Request) {
		protocolo.EscreverJSON(w, http.StatusOK, Manifesto)
	})
	mux.HandleFunc("GET /interno/contas/{conta}/app", s.lerApp)
	mux.HandleFunc("PUT /interno/contas/{conta}/app", s.gravarApp)
	mux.HandleFunc("POST /interno/contas/{conta}/conectar", s.iniciarAutorizacao)
	mux.HandleFunc("GET /interno/contas/{conta}/conexoes", s.listarConexoes)
	mux.HandleFunc("DELETE /interno/contas/{conta}/conexoes/{externa}", s.desconectar)
	mux.HandleFunc("POST /interno/contas/{conta}/conexoes/{externa}/sincronizar", s.sincronizar)
	mux.HandleFunc("DELETE /interno/contas/{conta}", s.removerConta)
	interno := protocolo.ExigirAssinatura([]byte(s.cfg.SegredoNucleo), mux)

	saude := http.NewServeMux()
	saude.HandleFunc("GET /healthz", s.saude)
	saude.Handle("/", interno)
	return saude
}

func (s *Servico) saude(w http.ResponseWriter, r *http.Request) {
	ctx, cancelar := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancelar()
	if err := s.pool.Ping(ctx); err != nil {
		protocolo.EscreverJSON(w, http.StatusServiceUnavailable, map[string]string{"banco": "sem resposta"})
		return
	}
	protocolo.EscreverJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// contaDaRota lê o {conta} da rota interna.
func contaDaRota(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	conta, err := uuid.Parse(r.PathValue("conta"))
	if err != nil {
		protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Conta inválida.")
		return uuid.Nil, false
	}
	return conta, true
}

func (s *Servico) erroInterno(w http.ResponseWriter, r *http.Request, onde string, err error) {
	s.log.ErrorContext(r.Context(), "falha no serviço da OLX", "onde", onde, "err", err)
	protocolo.EscreverErro(w, http.StatusInternalServerError, protocolo.ErroInvalido,
		fmt.Sprintf("Algo falhou no serviço da OLX (%s). Tente de novo em instantes.", onde))
}
