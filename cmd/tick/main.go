// Command tick é o relógio da plataforma: roda a cada N minutos (EventBridge →
// task Fargate, como a varredura) e dá o pulso a tudo que depende de tempo —
// os gatilhos de automação (sem_resposta, periodico, agendado), o tick das
// cadências de follow-up e, na virada de cada hora, o digest diário.
//
// Produção roda sem Redis/worker; este binário é o substituto deliberado do
// cron da fila. Cada rodada é idempotente dentro da janela: a busca por janela
// de tempo + a checagem de runs recentes seguram o disparo duplo.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/agenciabs7/kommohub/internal/adapter/armazenamento"
	"github.com/agenciabs7/kommohub/internal/adapter/elevenlabs"
	"github.com/agenciabs7/kommohub/internal/adapter/instagram"
	integracoes "github.com/agenciabs7/kommohub/internal/adapter/integracao"
	"github.com/agenciabs7/kommohub/internal/adapter/kommo"
	"github.com/agenciabs7/kommohub/internal/adapter/llm"
	"github.com/agenciabs7/kommohub/internal/adapter/mcp"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
	"github.com/agenciabs7/kommohub/internal/transport/http/handlers"
)

func main() {
	if err := run(); err != nil {
		slog.Error("tick falhou", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	janela := flag.Duration("janela", 5*time.Minute, "tamanho da janela do tick (igual ao intervalo do agendador)")
	// O digest deixou de ser automático; este sinalizador é a forma de pedir a
	// rodada de todas as contas quando alguém realmente quer o relatório.
	digest := flag.Bool("digest", false, "roda o digest de todas as contas configuradas (sob demanda; não roda no tick normal)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "tick")

	ctx := context.Background()
	db, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	// UMA rodada por vez: o EventBridge dispara a cada 5min SEM esperar a
	// anterior terminar, e duas rodadas sobrepostas mandavam o MESMO passo de
	// cadência e disparavam a MESMA regra duas vezes (o registro do run é
	// check-then-act, sem trava). A conexão dedicada segura o lock consultivo
	// até o processo morrer — task que trava é liberada pelo timeout do ECS.
	guarda, err := db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer guarda.Release()
	var sozinho bool
	if err := guarda.QueryRow(ctx, "SELECT pg_try_advisory_lock(4919373)").Scan(&sozinho); err != nil {
		return err
	}
	if !sozinho {
		fmt.Println("outra rodada do tick ainda está no ar; esta sai sem duplicar disparo")
		return nil
	}

	if cfg.SecretsKeyV1 == "" {
		return fmt.Errorf("SECRETS_KEY_V1 é obrigatória: o tick envia mensagens e toca o Kommo com as credenciais de cada conta")
	}
	abridor, err := crypto.NovoAbridorV1(cfg.SecretsKeyV1)
	if err != nil {
		return err
	}
	credenciais := credencial.NovoServico(postgres.NovoCredencialRepoV1(db), abridor)

	// O tick roda turno de agente (gatilhos de tempo e cadências), e o turno pode
	// enviar produto — então ele precisa do mesmo armazenamento que a API. Sem
	// isto, a mesma ferramenta funcionaria pela conversa e falharia pelo tick.
	midia, err := armazenamento.Novo(ctx, cfg.MidiaBucket)
	if err != nil {
		return err
	}

	motor := handlers.NovoServidor(handlers.Deps{
		Credenciais: credenciais,
		NovoKommo: func(sub, token, contaID string) account.KommoClient {
			return kommo.New(sub, token, nil, contaID, log, kommo.ComBase(cfg.KommoBaseURL))
		},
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
		ChaveOpenAIPlataforma:     cfg.OpenAIAPIKey,
		WhatsApp:                  uazapi.New(log),
		Instagram:                 instagram.New(log),
		Integracoes:               integracoes.MontarRegistro(cfg.Integracoes, config.SegredoDaIntegracao, log),
		CatalogoMCP:               mcp.New(log),
		Midia:                     midia,
		Pool:                      db,
		Log:                       log,
	})

	agora := time.Now()

	disparos, contasAuto, err := motor.RodarTickAutomacoesDeTodasAsContas(ctx, agora, *janela)
	if err != nil {
		return err
	}
	fmt.Printf("automações: %d disparo(s) em %d conta(s)\n", disparos, contasAuto)

	enviados, contasCad, err := motor.RodarTickDeTodasAsContas(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("cadências: %d passo(s) enviados em %d conta(s)\n", enviados, contasCad)

	// Quem escreveu fora do expediente espera a abertura. A passada só fala
	// nas contas que ligaram a opção, e só quando o expediente delas está
	// aberto — ver RodarTurnosAdiadosDaConta.
	adiados, contasAdi, err := motor.RodarTurnosAdiadosDeTodasAsContas(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("turnos adiados: %d respondido(s) em %d conta(s)\n", adiados, contasAdi)

	// Importação de planilha cujo processo morreu no meio (deploy, queda):
	// retoma de onde parou. Vem por ÚLTIMO e com prazo próprio (~90s) — as
	// janelas das automações acima não podem esperar uma lista grande.
	retomadas, err := motor.RetomarImportacoesDeTodasAsContas(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("importações retomadas: %d\n", retomadas)
	expiradas, limpas, err := motor.FaxinaDasImportacoes(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("importações expiradas: %d; linhas de planilha limpas: %d\n", expiradas, limpas)
	envios, err := motor.LimparEnviosAntigos(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("envios automáticos antigos removidos da fila: %d\n", envios)

	// O token do Instagram vale 60 dias e só se renova enquanto está vivo:
	// passou do prazo, a conta precisa ser conectada de novo na mão.
	renovados, expirados, err := motor.RenovarTokensDoInstagram(ctx, agora)
	if err != nil {
		return err
	}
	fmt.Printf("instagram: %d token(s) renovado(s), %d conta(s) expirada(s)\n", renovados, expirados)

	// O digest NÃO sai daqui: resumo, auditoria e relatório passaram a ser sob
	// demanda (por lead, ou o dia inteiro quando o gestor pede). Rodar sozinho
	// gastava IA em conversa que ninguém ia ler e mandava relatório que ninguém
	// pediu. Os caminhos manuais são POST /digest/run e POST /summaries/run;
	// -digest força a rodada de todas as contas quando alguém realmente quer.
	if *digest {
		rodados, err := motor.RodarDigestDeTodasAsContas(ctx, agora)
		if err != nil {
			return err
		}
		fmt.Printf("digest: %d conta(s) rodadas sob demanda\n", rodados)
	}
	return nil
}
