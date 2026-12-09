// Command worker consome as filas do KommoHub.
//
// Roda o mesmo código de domínio da API, mas atende jobs em vez de HTTP. É este
// processo que faz a IA responder, sincroniza com o Kommo, dispara as cadências
// e monta o digest diário.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"

	"github.com/agenciabs7/kommohub/internal/adapter/kommo"
	"github.com/agenciabs7/kommohub/internal/adapter/llm"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/queue"
	"github.com/agenciabs7/kommohub/internal/adapter/redis"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	"github.com/agenciabs7/kommohub/internal/platform/ratelimit"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
	"github.com/agenciabs7/kommohub/internal/transport/http/handlers"
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker não subiu", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "worker")
	log.Info("subindo")

	// O worker É a fila: sem Redis não há o que consumir. Melhor dizer isso na
	// subida do que ficar de pé sem processar nada.
	if !cfg.UsaRedis() {
		return errors.New("REDIS_ADDR não definido — o worker precisa de Redis para consumir as filas")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	rdb, err := redis.Connect(ctx, cfg.RedisAddr, cfg.RedisDB)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	if _, err := crypto.NewSealer(cfg.MasterKeyBytes()); err != nil {
		return err
	}

	limiter := ratelimit.New(rdb) // o cliente do Kommo fala atrás dele (limite por conta)

	// Serviço de credenciais: decifra os segredos do v1 (chave OpenAI, token do
	// uazapi). Sem a SECRETS_KEY_V1 os jobs de IA não têm como abrir a chave da
	// conta — ficam pendentes em vez de estourar no primeiro job.
	var servicoCredenciais *credencial.Servico
	if cfg.SecretsKeyV1 != "" {
		abridor, err := crypto.NovoAbridorV1(cfg.SecretsKeyV1)
		if err != nil {
			return fmt.Errorf("montando abridor de segredos do v1: %w", err)
		}
		servicoCredenciais = credencial.NovoServico(postgres.NovoCredencialRepoV1(db), abridor)
	} else {
		log.Warn("sem SECRETS_KEY_V1: jobs de IA (resumo, digest, reauditoria, cadência) ficam pendentes")
	}

	// A fábrica monta um cliente do Kommo por conta, atrás do rate limit — o
	// motor de automação usa para as ações de card (mover/preencher/tag).
	fabricaKommo := func(subdominio, token, contaID string) account.KommoClient {
		return kommo.New(subdominio, token, limiter, contaID, log)
	}

	// O worker reusa o mesmo núcleo dos handlers da API. Monta um Servidor
	// enxuto — credenciais, WhatsApp, Kommo e banco. Acesso/contas ficam nil de
	// propósito: os jobs não passam por autorização HTTP.
	motor := handlers.NovoServidor(handlers.Deps{
		Credenciais:             servicoCredenciais,
		NovoKommo:               fabricaKommo,
		NovoLLM:                 func(chave string) agent.LLM { return llm.NovoOpenAI(chave, cfg.OpenAIBaseURL) },
		NovoLLMDeepSeek:         func(chave string) agent.LLM { return llm.NovoDeepSeek(chave, cfg.DeepSeekBaseURL) },
		ChaveDeepSeekPlataforma: cfg.DeepSeekAPIKey,
		NovoLLMHermes:           llm.FabricaHermes(cfg.HermesBaseURL),
		ChaveHermesPlataforma:   cfg.HermesAPIKey,
		ModeloRapidoHermes:      cfg.HermesModeloRapido,
		GeradorHermes:           llm.NovoGeradorHermes(cfg.HermesBaseURL, cfg.HermesChaveAdmin),
		// Sem NovoVoz nem Midia de propósito: o worker não roda em produção, e
		// sem bucket a resposta em áudio cairia em texto de toda forma. Se o
		// worker um dia assumir o turno, a fiação de voz entra junto com a de
		// mídia.
		OpenAIBaseURL:         cfg.OpenAIBaseURL,
		ChaveOpenAIPlataforma: cfg.OpenAIAPIKey,
		WhatsApp:              uazapi.New(log),
		Pool:                  db,
		Log:                   log,
	})

	redisOpt := asynq.RedisClientOpt{Addr: cfg.RedisAddr, DB: cfg.RedisDB}

	srv := asynq.NewServer(redisOpt, asynq.Config{
		// Concorrência modesta de propósito: o gargalo é I/O externo (OpenAI,
		// Kommo, WhatsApp), e todos eles têm limite próprio. Subir isto sem
		// subir os limites só aumenta a fila de espera dentro do processo.
		Concurrency: 20,
		Queues:      queue.Prioridades,
		// Backoff exponencial com teto. Um 429 do Kommo ou um timeout da OpenAI
		// se resolve esperando; martelar não.
		RetryDelayFunc: asynq.RetryDelayFunc(func(n int, _ error, _ *asynq.Task) time.Duration {
			d := time.Duration(1<<uint(n)) * time.Second
			if d > 5*time.Minute {
				d = 5 * time.Minute
			}
			return d
		}),
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, t *asynq.Task, err error) {
			retried, _ := asynq.GetRetryCount(ctx)
			maxRetry, _ := asynq.GetMaxRetry(ctx)

			level := slog.LevelWarn
			if retried >= maxRetry {
				// Esgotou as tentativas: vai para a fila de arquivados e alguém
				// precisa olhar. Este é o log que vira alerta.
				level = slog.LevelError
			}

			log.LogAttrs(ctx, level, "job falhou",
				slog.String("type", t.Type()),
				slog.Int("tentativa", retried),
				slog.Int("max", maxRetry),
				slog.Any("err", err),
			)
		}),
		Logger: asynqSlog{log},
	})

	mux := asynq.NewServeMux()
	registrar(mux, log, motor, servicoCredenciais != nil)

	// O scheduler dispara os jobs periódicos. Como várias tasks do worker rodam
	// em paralelo no ECS, ele fica atrás de um lock — só uma instância agenda.
	sched := asynq.NewScheduler(redisOpt, &asynq.SchedulerOpts{
		Location: time.UTC,
		Logger:   asynqSlog{log},
	})
	if err := agendarPeriodicos(sched); err != nil {
		return err
	}

	go func() {
		if err := sched.Run(); err != nil {
			log.Error("scheduler parou", slog.Any("err", err))
		}
	}()

	go func() {
		<-ctx.Done()
		log.Info("encerrando")
		sched.Shutdown()
		srv.Shutdown()
	}()

	log.Info("consumindo filas", slog.Any("filas", queue.Prioridades))
	return srv.Run(mux)
}

// registrar liga cada tipo de job ao seu handler.
//
// Os jobs de IA (cadência, digest, resumo, reauditoria) já reusam o núcleo dos
// handlers via motor. Os demais seguem pendentes — cada um vira real na sua
// fase. A lista completa está aqui desde já porque ela É o inventário do que o
// worker faz, e olhar para ela é a forma mais rápida de entender o sistema.
func registrar(mux *asynq.ServeMux, log *slog.Logger, motor *handlers.Servidor, iaPronta bool) {
	pendente := func(tipo string) asynq.HandlerFunc {
		return func(ctx context.Context, t *asynq.Task) error {
			log.WarnContext(ctx, "job ainda não implementado",
				slog.String("type", tipo),
				slog.String("payload", string(t.Payload())),
			)
			return nil
		}
	}

	// Jobs de IA implementados. Sem credenciais do v1 (SECRETS_KEY_V1) não há
	// como abrir a chave da OpenAI da conta, então ficam pendentes.
	// Jobs que abrem segredos da conta (chave da OpenAI, token do Kommo) só rodam
	// com a SECRETS_KEY_V1; sem ela ficam pendentes. Inclui o motor de automações,
	// que precisa do token do Kommo para as ações de card.
	if iaPronta {
		mux.HandleFunc(queue.TipoTickCadencia, jobTickCadencia(motor, log))
		mux.HandleFunc(queue.TipoDigestDiario, jobDigest(motor, log))
		mux.HandleFunc(queue.TipoGerarResumo, jobGerarResumo(motor))
		mux.HandleFunc(queue.TipoReauditar, jobReauditar(motor))
		mux.HandleFunc(queue.TipoAvaliarAutomacoes, jobAvaliarAutomacoes(motor, log))
		mux.HandleFunc(queue.TipoTurnoAgente, jobTurnoAgente(motor, log))
	} else {
		for _, tipo := range []string{
			queue.TipoTickCadencia, queue.TipoDigestDiario,
			queue.TipoGerarResumo, queue.TipoReauditar, queue.TipoAvaliarAutomacoes,
			queue.TipoTurnoAgente,
		} {
			mux.HandleFunc(tipo, pendente(tipo))
		}
	}

	for _, tipo := range []string{
		queue.TipoTranscreverAudio,  // fase 2
		queue.TipoEnviarMensagem,    // fase 2
		queue.TipoSincronizarKommo,  // fase 1
		queue.TipoExecutarAutomacao, // fase 4 — execução direta de uma regra
		queue.TipoReplicarConfig,    // fase 6
		queue.TipoExpurgarRetencao,  // fase 6
		queue.TipoVerificarWhatsApp, // fase 2
		queue.TipoPublicarOutbox,    // fase 4
	} {
		mux.HandleFunc(tipo, pendente(tipo))
	}
}

// jobAvaliarAutomacoes é o gatilho do motor de automações: dado um evento
// (mensagem recebida, etapa alterada…), avalia as regras da conta e executa as
// que casam — cada ação de card mirando o card mais antigo.
func jobAvaliarAutomacoes(motor *handlers.Servidor, log *slog.Logger) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var p queue.AvaliarAutomacoes
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("payload de %s inválido: %w: %w", queue.TipoAvaliarAutomacoes, err, asynq.SkipRetry)
		}
		n, err := motor.RodarAutomacoesDoEvento(ctx, p.AccountID, p.Gatilho, p.ConversaID, p.Contexto)
		if err != nil {
			return err
		}
		if n > 0 {
			log.InfoContext(ctx, "automações disparadas",
				slog.Int("regras", n), slog.String("gatilho", p.Gatilho), slog.Any("conta", p.AccountID))
		}
		return nil
	}
}

// jobTurnoAgente roda o turno do agente de IA numa conversa: o modelo responde e
// usa ferramentas (mover/preencher/tag mirando o card mais antigo).
func jobTurnoAgente(motor *handlers.Servidor, log *slog.Logger) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var p queue.TurnoAgente
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("payload de %s inválido: %w: %w", queue.TipoTurnoAgente, err, asynq.SkipRetry)
		}
		_, err := motor.RodarTurnoAgente(ctx, p.AccountID, p.ConversaID)
		if err != nil {
			// Guardas (agente desligado, sem chave) não são falha de infra — o
			// turno simplesmente não roda, sem retentar.
			if errors.Is(err, agent.ErrAgenteDesligado) || errors.Is(err, agent.ErrSemChave) {
				log.InfoContext(ctx, "turno do agente pulado", slog.Any("motivo", err), slog.Any("conta", p.AccountID))
				return nil
			}
			return err
		}
		return nil
	}
}

// jobTickCadencia varre as contas e dispara os follow-ups vencidos.
func jobTickCadencia(motor *handlers.Servidor, log *slog.Logger) asynq.HandlerFunc {
	return func(ctx context.Context, _ *asynq.Task) error {
		enviados, contas, err := motor.RodarTickDeTodasAsContas(ctx)
		if err != nil {
			return err
		}
		if enviados > 0 {
			log.InfoContext(ctx, "tick de cadências",
				slog.Int("enviados", enviados), slog.Int("contas", contas))
		}
		return nil
	}
}

// jobDigest monta e envia o digest das contas cuja hora configurada é agora.
func jobDigest(motor *handlers.Servidor, log *slog.Logger) asynq.HandlerFunc {
	return func(ctx context.Context, _ *asynq.Task) error {
		rodados, err := motor.RodarDigestDeTodasAsContas(ctx, time.Now())
		if err != nil {
			return err
		}
		if rodados > 0 {
			log.InfoContext(ctx, "digest diário", slog.Int("rodados", rodados))
		}
		return nil
	}
}

// jobGerarResumo resume uma conversa. Payload inválido não se conserta com
// retry — pula direto para o arquivo.
func jobGerarResumo(motor *handlers.Servidor) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var p queue.GerarResumo
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("payload de %s inválido: %w: %w", queue.TipoGerarResumo, err, asynq.SkipRetry)
		}
		_, err := motor.GerarResumo(ctx, p.AccountID, p.ConversaID)
		return err
	}
}

// jobReauditar reavalia os resumos de uma conta contra as diretrizes atuais.
func jobReauditar(motor *handlers.Servidor) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var p queue.PorConta
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("payload de %s inválido: %w: %w", queue.TipoReauditar, err, asynq.SkipRetry)
		}
		_, err := motor.Reauditar(ctx, p.AccountID, nil)
		return err
	}
}

// agendarPeriodicos registra os jobs de relógio.
func agendarPeriodicos(s *asynq.Scheduler) error {
	periodicos := []struct {
		cron string
		tipo string
		fila string
	}{
		// O tick das cadências é o coração do follow-up: varre os enrollments
		// vencidos e manda o que precisa sair.
		{"* * * * *", queue.TipoTickCadencia, queue.FilaPadrao},
		// Publica os eventos do outbox que não saíram na transação.
		{"* * * * *", queue.TipoPublicarOutbox, queue.FilaCritica},
		// Confere se algum WhatsApp caiu — o alerta que o v1 promete e não entrega.
		{"*/5 * * * *", queue.TipoVerificarWhatsApp, queue.FilaPadrao},
		// O digest roda de hora em hora e decide, por conta, se é a hora dela.
		{"0 * * * *", queue.TipoDigestDiario, queue.FilaPadrao},
		// Expurgo de retenção, de madrugada.
		{"0 4 * * *", queue.TipoExpurgarRetencao, queue.FilaBaixa},
	}

	for _, p := range periodicos {
		if _, err := s.Register(p.cron, asynq.NewTask(p.tipo, nil), asynq.Queue(p.fila)); err != nil {
			return err
		}
	}
	return nil
}

// asynqSlog adapta o logger do asynq para o slog do resto do sistema.
type asynqSlog struct{ l *slog.Logger }

func (a asynqSlog) Debug(args ...any) { a.l.Debug(sprint(args)) }
func (a asynqSlog) Info(args ...any)  { a.l.Info(sprint(args)) }
func (a asynqSlog) Warn(args ...any)  { a.l.Warn(sprint(args)) }
func (a asynqSlog) Error(args ...any) { a.l.Error(sprint(args)) }
func (a asynqSlog) Fatal(args ...any) { a.l.Error(sprint(args)); os.Exit(1) }

func sprint(args []any) string {
	if len(args) == 0 {
		return ""
	}
	if s, ok := args[0].(string); ok {
		return s
	}
	return "asynq"
}
