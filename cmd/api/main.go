// Command api sobe o servidor HTTP do KommoHub.
package main

import (
	goredis "github.com/redis/go-redis/v9"

	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/agenciabs7/kommohub/internal/adapter/armazenamento"
	"github.com/agenciabs7/kommohub/internal/adapter/elevenlabs"
	"github.com/agenciabs7/kommohub/internal/adapter/instagram"
	integracoes "github.com/agenciabs7/kommohub/internal/adapter/integracao"
	"github.com/agenciabs7/kommohub/internal/adapter/kommo"
	"github.com/agenciabs7/kommohub/internal/adapter/llm"
	"github.com/agenciabs7/kommohub/internal/adapter/mcp"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/redis"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/acesso"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/chaveapi"
	"github.com/agenciabs7/kommohub/internal/domain/conta"
	"github.com/agenciabs7/kommohub/internal/domain/conversa"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	"github.com/agenciabs7/kommohub/internal/platform/ratelimit"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
	"github.com/agenciabs7/kommohub/internal/transport/http/handlers"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

func main() {
	if err := run(); err != nil {
		slog.Error("api não subiu", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "api")
	log.Info("subindo", slog.String("addr", cfg.HTTPAddr))

	// O contexto morre no SIGTERM, que é o que o ECS manda antes de trocar a task.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	// Redis é opcional: sem ele o painel funciona, mas sem tempo real, sem
	// filas e sem rate limit contra o Kommo. É o estado de produção hoje.
	var rdb *redis.Client
	if cfg.UsaRedis() {
		rdb, err = redis.Connect(ctx, cfg.RedisAddr, cfg.RedisDB)
		if err != nil {
			return err
		}
		defer func() { _ = rdb.Close() }()
	} else {
		log.Warn("sem Redis: filas e rate limit desligados; tempo real segue em processo (uma task)")
	}

	// O hub de tempo real sobe SEMPRE: com Redis o fanout cruza tasks; sem
	// Redis (modo solo, uma task) a entrega é em processo — onde todos estão.
	var barramento goredis.UniversalClient
	if rdb != nil {
		barramento = rdb.UniversalClient
	}
	hub := sse.NewHub(barramento, log)

	// Falha cedo se a chave mestra não abrir: melhor não subir do que subir e
	// descobrir no primeiro cliente que nenhum segredo decifra.
	sealer, err := crypto.NewSealer(cfg.MasterKeyBytes())
	if err != nil {
		return err
	}

	issuer := auth.NewIssuer(cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)

	var limiter *ratelimit.Limiter
	if rdb != nil {
		limiter = ratelimit.New(rdb)
	}

	// Os dois schemas convivem: o de produção para replicar o sistema, o alvo
	// para desenvolver as melhorias. Ver docs/decisoes.md, decisão 8.
	var servicoAcesso *acesso.Servico
	var repoContas conta.Repositorio
	var repoConversas conversa.Repositorio
	// As chaves de API só existem no schema de produção (migration 021): no
	// alvo o serviço fica nulo e as rotas dizem que não há chaves ali.
	var servicoChaves *chaveapi.Servico

	if cfg.SchemaDeProducao() {
		log.Info("falando com o schema de produção (29 tabelas do v1)")
		repoAcessoV1 := postgres.NovoAcessoRepoV1(db)
		// O cadastro self-service só existe contra o schema de produção: é lá que
		// a tabela orgs entra por DDL aditivo. Sem ComCadastros a rota responde
		// que o cadastro não está aberto, em vez de estourar em nil.
		servicoAcesso = acesso.NovoServicoSemEstado(repoAcessoV1, issuer).ComCadastros(repoAcessoV1)
		repoContas = postgres.NovoContaRepoV1(db)
		repoConversas = postgres.NovoConversaRepoV1(db)
		servicoChaves = chaveapi.NovoServico(postgres.NovoChaveAPIRepoV1(db))
	} else {
		servicoAcesso = acesso.NovoServico(postgres.NovoAcessoRepo(db), issuer)
		repoContas = postgres.NovoContaRepo(db)
		repoConversas = postgres.NovoConversaRepoV1(db)
	}

	servicoContas := conta.NovoServico(repoContas, postgres.NovoCofre(sealer), kommo.NovoTestador(limiter, log))
	servicoConversas := conversa.NovoServico(repoConversas, servicoContas)

	// Credenciais: decifra os segredos do v1 (token do Kommo, chave OpenAI…).
	// A SECRETS_KEY do v1 é uma chave AES-256 em hex; o abridor usa esse esquema,
	// confirmado contra os dados reais. Sem a chave — em desenvolvimento, por
	// exemplo — leads e contatos respondem "Kommo não conectado" em vez de 500.
	var servicoCredenciais *credencial.Servico
	if cfg.SecretsKeyV1 != "" {
		abridor, err := crypto.NovoAbridorV1(cfg.SecretsKeyV1)
		if err != nil {
			return fmt.Errorf("montando abridor de segredos do v1: %w", err)
		}
		servicoCredenciais = credencial.NovoServico(postgres.NovoCredencialRepoV1(db), abridor)
	} else {
		log.Warn("sem SECRETS_KEY_V1: leads e contatos do Kommo indisponíveis")
	}

	// A fábrica monta um cliente do Kommo por conta, atrás do rate limit.
	fabricaKommo := func(subdominio, token, contaID string) account.KommoClient {
		return kommo.New(subdominio, token, limiter, contaID, log, kommo.ComBase(cfg.KommoBaseURL))
	}

	// Bucket vazio devolve nil e não é erro: a instalação roda sem upload, e o
	// cadastro de produto por URL externa continua funcionando.
	midia, err := armazenamento.Novo(ctx, cfg.MidiaBucket)
	if err != nil {
		return err
	}

	api := handlers.NovoServidor(handlers.Deps{
		Acesso:      servicoAcesso,
		Contas:      servicoContas,
		Conversas:   servicoConversas,
		Credenciais: servicoCredenciais,
		NovoKommo:   fabricaKommo,
		// Sem esta fábrica o turno do agente aborta com "LLM indisponível" — a
		// ingestão gravava a mensagem e o lead ficava sem resposta. O binário da
		// API é o caminho vivo de produção (sem fila), então ela mora aqui também.
		NovoLLM:                   func(chave string) agent.LLM { return llm.NovoOpenAI(chave, cfg.OpenAIBaseURL) },
		NovoLLMDeepSeek:           func(chave string) agent.LLM { return llm.NovoDeepSeek(chave, cfg.DeepSeekBaseURL) },
		ChaveDeepSeekPlataforma:   cfg.DeepSeekAPIKey,
		NovoLLMHermes:             llm.FabricaHermes(cfg.HermesBaseURL),
		ChaveHermesPlataforma:     cfg.HermesAPIKey,
		ModeloRapidoHermes:        cfg.HermesModeloRapido,
		GeradorHermes:             llm.NovoGeradorHermes(cfg.HermesBaseURL, cfg.HermesChaveAdmin),
		NovoVoz:                   func(chave string) agent.Voz { return elevenlabs.NovoCliente(chave, cfg.ElevenLabsBaseURL) },
		ChaveElevenLabsPlataforma: cfg.ElevenLabsAPIKey,
		OpenAIBaseURL:             cfg.OpenAIBaseURL,
		WhatsApp:                  uazapi.New(log),
		Instagram:                 instagram.New(log),
		Integracoes:               integracoes.MontarRegistro(cfg.Integracoes, config.SegredoDaIntegracao, log),
		CatalogoMCP:               mcp.New(log),
		Midia:                     midia,
		Pool:                      db,
		PublicURL:                 cfg.PublicAPIURL,
		// A chave da agência: toda conta sem a sua usa esta. Vazia mantém o
		// comportamento antigo — conta sem chave própria fica sem IA.
		ChaveOpenAIPlataforma: cfg.OpenAIAPIKey,
		CookieSeguro:          cfg.IsProduction(),
		Log:                   log,
		Eventos:               hub,
		ChavesAPI:             servicoChaves,
	})

	srv := transport.NewServer(cfg.HTTPAddr, transport.NewRouter(transport.Deps{
		Cfg:             cfg,
		Log:             log,
		DB:              db,
		Redis:           rdb,
		Issuer:          issuer,
		API:             api,
		Eventos:         hub,
		AutorizarConta:  servicoConversas.AutorizarLeitura,
		AutenticarChave: handlers.AutenticadorDeChave(servicoChaves),
	}))

	// O despachante dos envios automáticos: cadência e automação enfileiram, e
	// ele envia um de cada vez por número, no ritmo do número. Vive com o
	// processo — o contexto do sinal o encerra junto com o servidor.
	go api.RodarDespachante(ctx)

	errc := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	log.Info("no ar", slog.String("addr", cfg.HTTPAddr))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		log.Info("encerrando")
	}

	// Drena os requests em voo. O prazo é maior que o timeout de leitura para
	// dar chance a um turno de IA em andamento de terminar.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}

	log.Info("encerrado")
	return nil
}
