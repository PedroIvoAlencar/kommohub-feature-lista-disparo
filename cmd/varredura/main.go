// Command varredura reconcilia as conversas ao card mais antigo do telefone,
// corrigindo as que caíram numa cópia "Autolead". O padrão é DRY-RUN (não grava);
// --gravar liga a escrita.
//
// É uma operação de DADOS DE PRODUÇÃO: roda contra o Kommo e o banco reais, num
// banco sem backup. Rode SEMPRE o dry-run primeiro, confira as amostras, e só
// então --gravar. Comece por uma conta e um --max pequeno antes de soltar em tudo.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/armazenamento"
	"github.com/agenciabs7/kommohub/internal/adapter/elevenlabs"
	"github.com/agenciabs7/kommohub/internal/adapter/kommo"
	"github.com/agenciabs7/kommohub/internal/adapter/llm"
	"github.com/agenciabs7/kommohub/internal/adapter/mcp"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/adapter/redis"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	"github.com/agenciabs7/kommohub/internal/platform/ratelimit"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
	"github.com/agenciabs7/kommohub/internal/transport/http/handlers"
)

func main() {
	if err := run(); err != nil {
		slog.Error("varredura falhou", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	contaFlag := flag.String("conta", "", "id da conta a varrer (vazio = todas)")
	gravar := flag.Bool("gravar", false, "grava as correções (padrão: dry-run, não grava nada)")
	conservador := flag.Bool("conservador", false, "adia as reancoragens (card atual de outro contato): grava só dedup e órfãs, lista o resto para revisão")
	novos := flag.Duration("novos", 0, "só as conversas criadas nesta janela recente (ex.: 20m) — o modo incremental da execução agendada; 0 = base inteira")
	maxConv := flag.Int("max", 0, "máximo de conversas por conta (0 = todas)")
	telefone := flag.String("tel", "", "modo diagnóstico: rastreia a resolução de card deste telefone (não grava nada)")
	lids := flag.Bool("lids", false, "modo LID: remapeia conversas chaveadas em @lid para o telefone real (dry-run; -gravar aplica)")
	regras := flag.String("regras", "", "modo diagnóstico: lista as automações de uma conta (gatilho, ações, execuções) — não grava")
	etapas := flag.String("etapas", "", "modo diagnóstico: lista as etapas (funil→etapa, id local) de uma conta — não grava")
	recriarRevalidar := flag.Bool("recriar-revalidar", false, "recria a regra Revalidar: diária, condição = etapa de entrada, ação reavaliar_ficha_etapa (dry-run; -gravar aplica)")
	agentes := flag.String("agentes", "", "modo diagnóstico: dumpa agente (prompt), etapas e allowed_stages atual das contas com reavaliação; 'todas' = todas, ou um id de conta — não grava")
	liberarAgend := flag.String("liberar-agendado", "", "libera no mover_card a etapa de agendamento que o playbook manda usar, com o critério do bloco <MOVIMENTACAO_DE_CARD> (dry-run; -gravar aplica); 'todas' ou um id de conta")
	lead := flag.String("lead", "", "modo diagnóstico: estado da conversa (IA ativa? etapa? vínculo Kommo?) e últimas mensagens de um lead — formato contaID:telefone — não grava")
	resetar := flag.String("resetar-lead", "", "teste: move o card do lead de volta para a entrada (Kommo) e reativa a IA — formato contaID:telefone (dry-run; -gravar aplica)")
	pipelines := flag.String("pipelines", "", "modo diagnóstico: dumpa pipelines+etapas com external_id das contas com reavaliação; 'todas' ou um id — não grava")
	kommoLeadFlag := flag.String("kommo-lead", "", "modo diagnóstico: pergunta ao Kommo o funil/etapa atual de um lead — formato contaID:leadExternoID — não grava")
	travar := flag.String("travar-mover", "", "freio: desliga o mover_card e esvazia allowed_stages (opt-in) das contas com reavaliação; 'todas' ou um id (dry-run; -gravar aplica)")
	aberturas := flag.Int("aberturas", 0, "modo diagnóstico: conversas criadas nas últimas N horas, com a direção da 1ª mensagem — mostra quem abriu card no CRM — não grava")
	camposIA := flag.String("campos-ia", "", "modo diagnóstico: lista os campos que a IA preenche; 'todas' ou um id de conta — não grava")
	contasDe := flag.String("contas-de", "", "modo diagnóstico: a que conta pertence cada conversa (ids separados por vírgula) e se a conta tem chave da OpenAI — não grava")
	resumosDiag := flag.Int("resumos", 0, "modo diagnóstico: quem criou resumo nas últimas N horas (via/modelo) — não grava")
	// Os DDLs que moravam aqui viraram migrations (internal/migrador/sql, 006 a
	// 009) e rodam sozinhos no deploy. As flags ficam só para dizer isso a quem
	// ainda as digitar — duas cópias do mesmo SQL divergiriam na primeira edição.
	ddlAntigo := map[string]*bool{
		"ddl":                 flag.Bool("ddl", false, "foi para o migrador (deploy/economico/migrar.sh)"),
		"ddl-org":             flag.Bool("ddl-org", false, "foi para o migrador (deploy/economico/migrar.sh)"),
		"ddl-etapas-agente":   flag.Bool("ddl-etapas-agente", false, "foi para o migrador (deploy/economico/migrar.sh)"),
		"ddl-resposta-adiada": flag.Bool("ddl-resposta-adiada", false, "foi para o migrador (deploy/economico/migrar.sh)"),
	}
	midiaOrfa := flag.Bool("midia-orfa", false, "marca a mídia sem produto apontando para ela; o ciclo de vida do bucket expira a marcada aos 90 dias (dry-run; -gravar aplica)")
	devolverConversas := flag.Duration("devolver-conversas", 0, "devolve para a IA as conversas assumidas em que nenhum humano falou nesta janela (ex.: 24h). Dry-run; -gravar aplica")
	webhookFiltros := flag.Bool("webhook-filtros", false, "conserta os filtros dos webhooks já registrados na uazapi (wasSentByApi e isGroupYes), sem apagar nenhum (dry-run; -gravar aplica)")
	webhookZap := flag.Bool("webhook-zap", false, "re-registra na uazapi a URL de entrada desta API, com o sufixo de tipo DESLIGADO (dry-run; -gravar aplica)")
	semAgente := flag.Bool("sem-agente", false, "modo diagnóstico: contas sem linha em ai_agents — a tela do agente dá 500 nelas (dry-run; -gravar cria com os padrões do schema)")
	runsDiag := flag.Int("runs", 0, "modo diagnóstico: que leads a automação executou nas últimas N horas, com o resultado campo a campo e se deu tudo certo — não grava")
	card := flag.String("card", "", "modo diagnóstico: por que a IA não reavaliou ESTE card — formato contaID:leadExternoID — não grava")
	explicar := flag.String("explicar-ficha", "", "modo diagnóstico: replica a extração de ficha de um card SEM escrever e mostra a decisão campo a campo — formato contaID:leadExternoID")
	reavaliarAgora := flag.Bool("reavaliar-agora", false, "roda a reavaliação de ficha AGORA nas contas com a automação ativa (dry-run; -gravar aplica)")
	janela := flag.Duration("janela", 7*24*time.Hour, "com -reavaliar-agora: só conversas com mensagem nesta janela")
	teto := flag.Int("teto", 40, "com -reavaliar-agora: máximo de conversas por conta")
	preencherEtapasFlag := flag.Bool("preencher-etapas", false, "preenche funil/etapa das conversas que nasceram sem eles, lendo o card no CRM (dry-run; -gravar aplica)")
	comEtapa := flag.Bool("com-etapa", false, "com -reavaliar-agora: TAMBÉM move o card (dispara salesbot do Kommo); padrão é só preencher a ficha")
	desligarCampo := flag.String("desligar-campo", "", "com -campos-ia: desliga o ai_fill dos campos cujo nome contém este texto (dry-run; -gravar aplica)")
	reverterFunilTesteFlag := flag.Bool("reverter-funil-teste", false, "conserta os 56 leads do Marcio Santos que a reavaliação diária arrastou para o funil de testes entre 19/08 e 22/08 (etapa liberada errada) — devolve cada um à etapa de origem (dry-run; -gravar aplica)")
	funilPrincipal := flag.String("definir-funil-principal", "", "marca um funil como padrão da conta no Kommo (is_main) — é para onde cai todo lead criado sem funil explícito, inclusive os que o próprio Kommo cria (formulário, anúncio); formato contaID:funilExternoID (dry-run; -gravar aplica)")
	transcreverAudios := flag.Int("transcrever-audios", 0, "reprocessa as notas de voz das últimas N horas que ficaram sem transcrição (o download da mídia falhava e o áudio ficava mudo para a IA); todas as contas, ou só a de -conta (dry-run conta sem gastar Whisper; -gravar transcreve)")
	restaurarCI := flag.Bool("restaurar-contato-inicial", false, "desfaz o estrago da regra '2h sem resposta' na conta do Marcio Santos: devolve cada card arrastado para Contato inicial Ligação à etapa de onde saiu (webhook do Kommo guarda a origem), SÓ se ainda estiver lá (dry-run; -gravar aplica)")
	ressincEtapas := flag.Bool("ressincronizar-etapas", false, "compara o funil/etapa LOCAL de cada conversa com a etapa REAL do card no Kommo e corrige as divergentes — é a defasagem que faz condição de etapa casar errado; todas as contas, ou só a de -conta (dry-run; -gravar aplica)")
	repontarWebhooksFlag := flag.String("repontar-webhooks", "", "re-registra no uazapi o webhook de todo número cujo destino atual seja diferente desta base pública (ex.: https://kommohub.zielhub.com/api) — corrige registro feito com URL http que o ALB redireciona em 301 e o provedor converte o POST em GET (dry-run; -gravar aplica)")
	adotarEtapasSolo := flag.Bool("adotar-etapas-solo", false, "contas SEM Kommo: conversas sem etapa adotam o primeiro funil/primeira etapa da conta — a entrada do lead no CRM nativo (dry-run; -gravar aplica)")
	conferirWebhooksFlag := flag.Bool("conferir-webhooks", false, "consulta no servidor uazapi o webhook registrado de cada número cadastrado — para saber se as mensagens têm para onde ser entregues (só leitura)")
	testarMCPFlag := flag.Bool("testar-mcp", false, "testa o catálogo MCP das contas conectadas: negocia com o servidor, lista as ferramentas e roda a busca de -consulta — a mesma que o agente faria na conversa (só leitura)")
	consultaFlag := flag.String("consulta", "", "o que buscar no catálogo com -testar-mcp (ex.: NT-150)")
	filtrosFlag := flag.String("filtros", "", "com -testar-mcp: filtros tipados em JSON, com os nomes que o servidor declara (ex.: '{\"categories\":[\"CAMA_BOX\"],\"sizeLabel\":\"CASAL\"}')")
	ressincCatalogo := flag.String("ressincronizar-catalogo", "", "relê funis e etapas do Kommo e reescreve o espelho local de uma conta (o 'Sincronizar' do painel, pela linha de comando) — conserta etapa que sumiu do funil, como ganha/perdida (dry-run; -gravar aplica)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "varredura")

	ctx := context.Background()
	// A banca e o smoke dos provedores antes de tudo: eles não usam o pool de
	// escrita que os outros modos abrem abaixo.
	if tratado, err := modoDaBanca(ctx, cfg, log); tratado {
		return err
	}

	db, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	if cfg.SecretsKeyV1 == "" {
		return fmt.Errorf("SECRETS_KEY_V1 é obrigatória: a varredura precisa abrir o token do Kommo de cada conta")
	}
	abridor, err := crypto.NovoAbridorV1(cfg.SecretsKeyV1)
	if err != nil {
		return err
	}
	credenciais := credencial.NovoServico(postgres.NovoCredencialRepoV1(db), abridor)

	// Rate limit por conta quando há Redis; sem Redis, o cliente do Kommo roda sem
	// o balde (aceitável numa varredura pontual e sequencial).
	var limiter *ratelimit.Limiter
	if cfg.UsaRedis() {
		if rdb, err := redis.Connect(ctx, cfg.RedisAddr, cfg.RedisDB); err == nil {
			defer func() { _ = rdb.Close() }()
			limiter = ratelimit.New(rdb)
		}
	}

	fabrica := func(sub, token, contaID string) account.KommoClient {
		return kommo.New(sub, token, limiter, contaID, log, kommo.ComBase(cfg.KommoBaseURL))
	}
	motor := handlers.NovoServidor(handlers.Deps{
		Credenciais: credenciais,
		NovoKommo:   fabrica,
		// Sem o LLM injetado a reavaliação em lote responde "LLM indisponível
		// neste processo" — a varredura precisa falar com a OpenAI como a API.
		NovoLLM:                   func(chave string) agent.LLM { return llm.NovoOpenAI(chave, cfg.OpenAIBaseURL) },
		NovoLLMDeepSeek:           func(chave string) agent.LLM { return llm.NovoDeepSeek(chave, cfg.DeepSeekBaseURL) },
		NovoLLMHermes:             llm.FabricaHermes(cfg.HermesBaseURL),
		ChaveHermesPlataforma:     cfg.HermesAPIKey,
		ModeloRapidoHermes:        cfg.HermesModeloRapido,
		GeradorHermes:             llm.NovoGeradorHermes(cfg.HermesBaseURL, cfg.HermesChaveAdmin),
		NovoVoz:                   func(chave string) agent.Voz { return elevenlabs.NovoCliente(chave, cfg.ElevenLabsBaseURL) },
		ChaveElevenLabsPlataforma: cfg.ElevenLabsAPIKey,
		OpenAIBaseURL:             cfg.OpenAIBaseURL,
		// O reprocessamento de áudio baixa a mídia do provedor; sem o WhatsApp
		// injetado a transcrição devolve vazio em silêncio.
		WhatsApp:    uazapi.New(log),
		CatalogoMCP: mcp.New(log),
		Pool:        db,
		Log:         log,
	})

	if *telefone != "" {
		return diagnosticarTelefone(ctx, db, credenciais, fabrica, *telefone)
	}

	if *lids {
		return corrigirLIDs(ctx, db, *gravar)
	}

	if *regras != "" {
		if *regras == "reavaliar" {
			return scanReavaliar(ctx, db, *gravar)
		}
		id, err := uuid.Parse(*regras)
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		return diagnosticarRegras(ctx, db, id)
	}

	if *etapas != "" {
		id, err := uuid.Parse(*etapas)
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		return diagnosticarEtapas(ctx, db, id)
	}

	if *recriarRevalidar {
		return recriarRevalidarRegras(ctx, db, *gravar)
	}

	if *agentes != "" {
		var filtro uuid.UUID
		if *agentes != "todas" {
			id, err := uuid.Parse(*agentes)
			if err != nil {
				return fmt.Errorf("use -agentes todas ou -agentes <id da conta>: %w", err)
			}
			filtro = id
		}
		return diagnosticarAgentes(ctx, db, filtro)
	}

	if *lead != "" {
		partes := strings.SplitN(*lead, ":", 2)
		if len(partes) != 2 {
			return fmt.Errorf("use -lead contaID:telefone")
		}
		id, err := uuid.Parse(strings.TrimSpace(partes[0]))
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		return diagnosticarLead(ctx, db, id, strings.TrimSpace(partes[1]))
	}

	if *aberturas > 0 {
		return diagnosticarAberturas(ctx, db, *aberturas)
	}

	for nome, pedido := range ddlAntigo {
		if *pedido {
			return fmt.Errorf("-%s foi para o migrador: as migrations rodam sozinhas no deploy; para ver ou aplicar à mão, deploy/economico/migrar.sh status|aplicar", nome)
		}
	}
	if *midiaOrfa {
		return marcarMidiaOrfa(ctx, db, cfg.MidiaBucket, *gravar)
	}
	if *devolverConversas > 0 {
		return devolverConversasParaIA(ctx, db, *devolverConversas, *gravar)
	}
	if *webhookFiltros {
		return consertarFiltrosDeWebhook(ctx, db, credenciais, log, *gravar)
	}
	if *webhookZap {
		return reregistrarWebhookZap(ctx, db, credenciais, cfg.PublicAPIURL, log, *gravar)
	}
	if *semAgente {
		return contasSemAgente(ctx, db, *gravar)
	}
	if *runsDiag > 0 {
		return diagnosticarRuns(ctx, db, *runsDiag)
	}
	if *resumosDiag > 0 {
		return diagnosticarResumos(ctx, db, *resumosDiag)
	}

	if *contasDe != "" {
		return diagnosticarContasDasConversas(ctx, db, *contasDe)
	}

	if *explicar != "" {
		partes := strings.SplitN(*explicar, ":", 2)
		if len(partes) != 2 {
			return fmt.Errorf("use -explicar-ficha contaID:leadExternoID")
		}
		id, err := uuid.Parse(strings.TrimSpace(partes[0]))
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		leadID, err := strconv.ParseInt(strings.TrimSpace(partes[1]), 10, 64)
		if err != nil {
			return fmt.Errorf("id de card inválido: %w", err)
		}
		var convID uuid.UUID
		if err := db.QueryRow(ctx, `SELECT id FROM conversations WHERE account_id=$1 AND external_lead_id=$2 ORDER BY created_at LIMIT 1`, id, leadID).Scan(&convID); err != nil {
			return fmt.Errorf("nenhuma conversa vinculada ao card %d: %w", leadID, err)
		}
		fmt.Printf("\n== Por que a ficha do card %d saiu assim ==\n\n", leadID)
		fmt.Println(motor.ExplicarFicha(ctx, id, convID))
		return nil
	}

	if *preencherEtapasFlag {
		return preencherEtapas(ctx, db, motor, *teto, *gravar)
	}

	if *reavaliarAgora {
		return reavaliarEmLote(ctx, db, motor, *janela, *teto, *comEtapa, *gravar)
	}

	if *card != "" {
		partes := strings.SplitN(*card, ":", 2)
		if len(partes) != 2 {
			return fmt.Errorf("use -card contaID:leadExternoID")
		}
		id, err := uuid.Parse(strings.TrimSpace(partes[0]))
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		leadID, err := strconv.ParseInt(strings.TrimSpace(partes[1]), 10, 64)
		if err != nil {
			return fmt.Errorf("id de card inválido: %w", err)
		}
		diagnosticarCard(ctx, db, id, leadID)
		return nil
	}

	if *camposIA != "" {
		var filtro uuid.UUID
		if *camposIA != "todas" {
			id, err := uuid.Parse(*camposIA)
			if err != nil {
				return fmt.Errorf("use -campos-ia todas ou -campos-ia <id da conta>: %w", err)
			}
			filtro = id
		}
		return diagnosticarCamposIA(ctx, db, filtro, *desligarCampo, *gravar)
	}

	if *travar != "" {
		var filtro uuid.UUID
		if *travar != "todas" {
			id, err := uuid.Parse(*travar)
			if err != nil {
				return fmt.Errorf("use -travar-mover todas ou -travar-mover <id da conta>: %w", err)
			}
			filtro = id
		}
		return travarMover(ctx, db, filtro, *gravar)
	}

	if *kommoLeadFlag != "" {
		partes := strings.SplitN(*kommoLeadFlag, ":", 2)
		if len(partes) != 2 {
			return fmt.Errorf("use -kommo-lead contaID:leadExternoID")
		}
		id, err := uuid.Parse(strings.TrimSpace(partes[0]))
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		leadID, err := strconv.ParseInt(strings.TrimSpace(partes[1]), 10, 64)
		if err != nil {
			return fmt.Errorf("id de lead inválido: %w", err)
		}
		return kommoLead(ctx, credenciais, fabrica, id, leadID)
	}

	if *ressincCatalogo != "" {
		id, err := uuid.Parse(*ressincCatalogo)
		if err != nil {
			return fmt.Errorf("use -ressincronizar-catalogo <id da conta>: %w", err)
		}
		return ressincronizarCatalogo(ctx, db, credenciais, fabrica, motor, id, *gravar)
	}

	if *pipelines != "" {
		var filtro uuid.UUID
		if *pipelines != "todas" {
			id, err := uuid.Parse(*pipelines)
			if err != nil {
				return fmt.Errorf("use -pipelines todas ou -pipelines <id da conta>: %w", err)
			}
			filtro = id
		}
		return diagnosticarPipelines(ctx, db, filtro)
	}

	if *resetar != "" {
		partes := strings.SplitN(*resetar, ":", 2)
		if len(partes) != 2 {
			return fmt.Errorf("use -resetar-lead contaID:telefone")
		}
		id, err := uuid.Parse(strings.TrimSpace(partes[0]))
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		return resetarLead(ctx, db, credenciais, fabrica, id, strings.TrimSpace(partes[1]), *gravar)
	}

	if *reverterFunilTesteFlag {
		return reverterFunilTeste(ctx, db, credenciais, fabrica, *gravar)
	}

	if *transcreverAudios > 0 {
		return transcreverAudiosPendentes(ctx, db, motor, *contaFlag, *transcreverAudios, *gravar)
	}

	if *restaurarCI {
		return restaurarContatoInicial(ctx, db, credenciais, fabrica, *gravar)
	}

	if *ressincEtapas {
		return ressincronizarEtapas(ctx, db, motor, credenciais, fabrica, *contaFlag, *gravar)
	}

	if *testarMCPFlag {
		return testarMCP(ctx, db, credenciais, log, *consultaFlag, *filtrosFlag)
	}

	if *conferirWebhooksFlag {
		return conferirWebhooks(ctx, db, credenciais, log)
	}

	if *adotarEtapasSolo {
		return adotarEtapasNoSolo(ctx, db, *gravar)
	}

	if *repontarWebhooksFlag != "" {
		return repontarWebhooks(ctx, db, credenciais, log, *repontarWebhooksFlag, *gravar)
	}

	if *funilPrincipal != "" {
		partes := strings.SplitN(*funilPrincipal, ":", 2)
		if len(partes) != 2 {
			return fmt.Errorf("use -definir-funil-principal contaID:funilExternoID")
		}
		id, err := uuid.Parse(strings.TrimSpace(partes[0]))
		if err != nil {
			return fmt.Errorf("id de conta inválido: %w", err)
		}
		externoID, err := strconv.ParseInt(strings.TrimSpace(partes[1]), 10, 64)
		if err != nil {
			return fmt.Errorf("id externo do funil inválido: %w", err)
		}
		return definirFunilPrincipal(ctx, db, credenciais, fabrica, id, externoID, *gravar)
	}

	if *liberarAgend != "" {
		var filtro uuid.UUID
		if *liberarAgend != "todas" {
			id, err := uuid.Parse(*liberarAgend)
			if err != nil {
				return fmt.Errorf("use -liberar-agendado todas ou -liberar-agendado <id da conta>: %w", err)
			}
			filtro = id
		}
		return liberarAgendado(ctx, db, filtro, *gravar)
	}

	contas, err := contasAlvo(ctx, db, *contaFlag)
	if err != nil {
		return err
	}

	// Modo incremental: só as conversas criadas na janela recente. desde zero
	// (o padrão) varre a base inteira.
	var desde time.Time
	if *novos > 0 {
		desde = time.Now().Add(-*novos)
	}

	modo := "DRY-RUN (não grava)"
	if *gravar {
		modo = "GRAVANDO correções"
	}
	if *conservador {
		modo += ", CONSERVADOR (adia reancoragens)"
	}
	if *novos > 0 {
		modo += fmt.Sprintf(", INCREMENTAL (novos dos últimos %s)", *novos)
	}
	fmt.Printf("\n== Varredura de cards duplicados — %s — %d conta(s) ==\n\n", modo, len(contas))

	var totEx, totDup, totFix, totReanc int
	for _, id := range contas {
		rel, err := motor.VarrerCardsDuplicados(ctx, id, *gravar, *conservador, desde, *maxConv)
		if err != nil {
			fmt.Printf("conta %s: erro — %v\n", id, err)
			continue
		}
		totEx += rel.Examinadas
		totDup += rel.EmDuplicata
		totFix += rel.Corrigidas
		totReanc += len(rel.Reancoragens)
		imprimir(id, rel, *gravar)
	}

	fmt.Printf("\n== Total: %d examinadas · %d em duplicata · %d corrigidas · %d reancoragens ==\n", totEx, totDup, totFix, totReanc)
	if !*gravar && totDup > 0 {
		fmt.Println("Foi só dry-run. Confira as amostras e rode de novo com --gravar para aplicar.")
	}
	if *conservador && totReanc > 0 {
		fmt.Printf("Modo conservador: %d reancoragens NÃO gravadas — confira a lista [reanc] e decida.\n", totReanc)
	}
	return nil
}

func contasAlvo(ctx context.Context, db *pgxpool.Pool, conta string) ([]uuid.UUID, error) {
	if conta != "" {
		id, err := uuid.Parse(conta)
		if err != nil {
			return nil, fmt.Errorf("id de conta inválido: %w", err)
		}
		return []uuid.UUID{id}, nil
	}
	todas, err := dbv1.New(db).ListarTodasAsContasV1(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(todas))
	for _, c := range todas {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

func imprimir(conta uuid.UUID, rel handlers.RelatorioVarredura, gravou bool) {
	fmt.Printf("conta %s: %d examinadas · %d sem telefone · %d sem card no Kommo · %d em duplicata",
		conta, rel.Examinadas, rel.SemTelefone, rel.SemCardNoKommo, rel.EmDuplicata)
	if rel.FalhasLeitura > 0 {
		fmt.Printf(" · %d puladas por falha de leitura", rel.FalhasLeitura)
	}
	if gravou {
		fmt.Printf(" · %d corrigidas", rel.Corrigidas)
	}
	fmt.Println()
	// No dry-run mostramos só a prévia (Amostras, ≤30). Ao gravar, despejamos TODA
	// correção aplicada (Aplicadas) — é a trilha de reversão: para desfazer, basta
	// regravar o `card ATUAL` de cada linha (ATUAL=0 significa voltar para NULL).
	linhas := rel.Amostras
	if gravou {
		linhas = rel.Aplicadas
	}
	for _, a := range linhas {
		fmt.Printf("    conversa %s (tel %s): card %d → %d\n", a.ConversaID, a.Telefone, a.CardAtual, a.CardAntigo)
	}
	// As reancoragens (card atual de outro contato) saem sempre marcadas — são a
	// lista de revisão. No modo conservador elas NÃO foram gravadas.
	for _, a := range rel.Reancoragens {
		fmt.Printf("    [reanc] conversa %s (tel %s): card %d → %d\n", a.ConversaID, a.Telefone, a.CardAtual, a.CardAntigo)
	}
}

// ---------------------------------------------------------------- correção de LIDs

// corrigirLIDs remapeia as conversas que nasceram chaveadas num @lid (o
// identificador de privacidade do WhatsApp) para o telefone REAL. O número real
// vem do próprio dado que o uazapi já entregou: os objetos-chat em webhook_events
// guardam wa_chatlid (o LID) ao lado de wa_chatid (o telefone). Só UPDATE de
// phone/chat_id — nunca deleta; a conversa passa a casar com o card por telefone
// e a varredura reancora o vínculo depois. Imprime a trilha (de→para) para
// reversão. Conversa @lid SEM mapeamento (número da própria conta, agregado) é
// deixada como está e listada para revisão.
func corrigirLIDs(ctx context.Context, db *pgxpool.Pool, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO o remapeamento"
	}
	fmt.Printf("\n== Correção de conversas @lid — %s ==\n\n", modo)

	rows, err := db.Query(ctx,
		`SELECT c.id, c.account_id, a.name, c.name, c.chat_id, c.phone
		 FROM conversations c JOIN accounts a ON a.id = c.account_id
		 WHERE c.chat_id LIKE '%@lid' ORDER BY c.created_at`)
	if err != nil {
		return err
	}
	type alvo struct {
		id, conta                           uuid.UUID
		contaNome, nome, chatID, phoneVelho string
	}
	var alvos []alvo
	for rows.Next() {
		var a alvo
		if err := rows.Scan(&a.id, &a.conta, &a.contaNome, &a.nome, &a.chatID, &a.phoneVelho); err != nil {
			rows.Close()
			return err
		}
		alvos = append(alvos, a)
	}
	rows.Close()

	remapeadas, semMapa := 0, 0
	for _, a := range alvos {
		lid := digitos(a.chatID)
		var waChatid, waPhone *string
		err := db.QueryRow(ctx,
			`SELECT (payload::jsonb)->'chat'->>'wa_chatid', (payload::jsonb)->'chat'->>'phone'
			 FROM webhook_events
			 WHERE account_id = $1 AND (payload::jsonb)->'chat'->>'wa_chatlid' = $2
			 ORDER BY created_at DESC LIMIT 1`, a.conta, lid+"@lid").Scan(&waChatid, &waPhone)
		if err != nil || waChatid == nil || *waChatid == "" {
			fmt.Printf("  [%s] %q chat=%s → SEM mapeamento (provável número próprio/agregado) — deixada como está\n",
				a.contaNome, a.nome, a.chatID)
			semMapa++
			continue
		}
		chatNovo := *waChatid
		phoneNovo := digitos(chatNovo)
		if phoneNovo == "" {
			fmt.Printf("  [%s] %q → wa_chatid %q sem dígitos — pulada\n", a.contaNome, a.nome, chatNovo)
			semMapa++
			continue
		}

		// O telefone real pode JÁ ter conversa própria (a pessoa escreveu pelos
		// dois identificadores). Regravar o phone criaria a segunda conversa do
		// mesmo número — a classe de duplicata que o resto do sistema caça. O
		// caso é de MESCLA (mensagens de uma para a outra), decisão manual.
		var jaExiste int
		if err := db.QueryRow(ctx,
			`SELECT count(*) FROM conversations WHERE account_id=$1 AND phone=$2 AND id<>$3`,
			a.conta, phoneNovo, a.id).Scan(&jaExiste); err == nil && jaExiste > 0 {
			fmt.Printf("  [%s] %q → tel %s JÁ TEM conversa própria — pulada (mescla manual)\n",
				a.contaNome, a.nome, phoneNovo)
			semMapa++
			continue
		}

		fmt.Printf("  [%s] %q: de[tel=%s chat=%s] para[tel=%s chat=%s]\n",
			a.contaNome, a.nome, a.phoneVelho, a.chatID, phoneNovo, chatNovo)
		if gravar {
			if _, err := db.Exec(ctx,
				`UPDATE conversations SET phone=$1, chat_id=$2 WHERE id=$3`,
				phoneNovo, chatNovo, a.id); err != nil {
				fmt.Printf("    FALHA ao remapear: %v\n", err)
				continue
			}
		}
		remapeadas++
	}

	fmt.Printf("\n== Total: %d remapeadas · %d sem mapeamento · %d @lid no total ==\n", remapeadas, semMapa, len(alvos))
	if !gravar && remapeadas > 0 {
		fmt.Println("Foi dry-run. Confira o de→para e rode de novo com -lids -gravar para aplicar.")
		fmt.Println("Depois, rode a varredura normal (-gravar) para reancorar os cards pelo telefone real.")
	}
	return nil
}

// ---------------------------------------------------------------- diagnóstico de automações

// diagnosticarRegras despeja as automações de uma conta — gatilho, ações,
// condições, ativa, contagem — e, para cada regra, quantas execuções houve nas
// últimas 24h e 2h. É a ferramenta de "por que a reavaliação de ficha roda tanto
// nesta conta?": mostra qual regra tem reavaliar_ficha e em que gatilho.
func diagnosticarRegras(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID) error {
	fmt.Printf("\n== Automações da conta %s ==\n\n", conta)

	rows, err := db.Query(ctx,
		`SELECT id, name, trigger_type, trigger_desc, active, exec_count,
		        conditions::text, actions::text
		 FROM automation_rules WHERE account_id = $1 ORDER BY sort, name`, conta)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id uuid.UUID
		var nome, gatilho, desc, cond, acoes string
		var ativa bool
		var exec int32
		if err := rows.Scan(&id, &nome, &gatilho, &desc, &ativa, &exec, &cond, &acoes); err != nil {
			return err
		}
		n++
		estado := "ATIVA"
		if !ativa {
			estado = "inativa"
		}
		marca := ""
		if strings.Contains(acoes, "reavaliar") {
			marca = "  <<< tem reavaliar_ficha"
		}
		fmt.Printf("regra %q [%s] gatilho=%s exec_total=%d%s\n", nome, estado, gatilho, exec, marca)
		if strings.TrimSpace(desc) != "" {
			fmt.Printf("  trigger_desc: %s\n", corta(desc, 200))
		}
		fmt.Printf("  condições: %s\n", corta(cond, 200))
		fmt.Printf("  ações: %s\n", corta(acoes, 300))

		var run24, run2 int64
		_ = db.QueryRow(ctx,
			`SELECT count(*) FROM automation_runs WHERE rule_id=$1 AND created_at > now() - interval '24 hours'`, id).Scan(&run24)
		_ = db.QueryRow(ctx,
			`SELECT count(*) FROM automation_runs WHERE rule_id=$1 AND created_at > now() - interval '2 hours'`, id).Scan(&run2)
		fmt.Printf("  execuções: %d nas últimas 24h, %d nas últimas 2h\n\n", run24, run2)
	}
	if n == 0 {
		fmt.Println("nenhuma automação nesta conta")
	}
	return nil
}

// scanReavaliar varre TODAS as contas atrás de regras com reavaliar_ficha —
// achando de onde vem a tempestade de reavaliação (qual conta, qual gatilho,
// quantas execuções recentes).
func scanReavaliar(ctx context.Context, db *pgxpool.Pool, gravar bool) error {
	modo := "listagem (não grava)"
	if gravar {
		modo = "DESATIVANDO as ativas"
	}
	fmt.Printf("\n== Regras com reavaliar_ficha (todas as contas) — %s ==\n\n", modo)
	rows, err := db.Query(ctx,
		`SELECT r.id, r.account_id, a.name, r.name, r.trigger_type, r.active, r.exec_count
		 FROM automation_rules r JOIN accounts a ON a.id = r.account_id
		 WHERE r.actions::text LIKE '%reavaliar%'
		 ORDER BY r.exec_count DESC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, conta uuid.UUID
		var contaNome, nome, gatilho string
		var ativa bool
		var exec int32
		if err := rows.Scan(&id, &conta, &contaNome, &nome, &gatilho, &ativa, &exec); err != nil {
			return err
		}
		n++
		estado := "ATIVA"
		if !ativa {
			estado = "inativa"
		}
		var run24, run2 int64
		_ = db.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE rule_id=$1 AND created_at > now() - interval '24 hours'`, id).Scan(&run24)
		_ = db.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE rule_id=$1 AND created_at > now() - interval '2 hours'`, id).Scan(&run2)
		fmt.Printf("[%s] conta %q regra %q gatilho=%s exec_total=%d · runs 24h=%d 2h=%d\n",
			estado, contaNome, nome, gatilho, exec, run24, run2)

		// Só as ATIVAS são desativadas. Trilha de reversão: para religar, é
		// UPDATE automation_rules SET active=true WHERE id='<este id>'.
		if gravar && ativa {
			if _, err := db.Exec(ctx, `UPDATE automation_rules SET active=false WHERE id=$1`, id); err != nil {
				fmt.Printf("  FALHA ao desativar: %v\n", err)
				continue
			}
			fmt.Printf("  [DESATIVADA] id=%s (reverter: UPDATE automation_rules SET active=true WHERE id='%s')\n", id, id)
		}
	}
	if n == 0 {
		fmt.Println("nenhuma regra com reavaliar_ficha em conta alguma")
	}
	return nil
}

// recriarRevalidarRegras reescreve a regra "Revalidar" de cada conta na forma
// segura pedida pelo usuário: gatilho periódico DIÁRIO (1440 min), condição =
// etapa de ENTRADA da conta (o primeiro estágio do primeiro funil — onde os
// leads novos chegam), ação reavaliar_ficha_etapa. Assim revalida e avança só os
// leads recém-chegados, 1×/dia, em vez de martelar todo o funil de hora em hora.
// Reaproveita a regra desativada (UPDATE, não cria linha nova). Dry-run mostra o
// plano por conta; -gravar aplica.
func recriarRevalidarRegras(ctx context.Context, db *pgxpool.Pool, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO a recriação"
	}
	fmt.Printf("\n== Recriar Revalidar (diária, só etapa de entrada, avança card) — %s ==\n\n", modo)

	// Uma regra Revalidar/validar ficha por conta (a que tem reavaliar).
	rows, err := db.Query(ctx,
		`SELECT DISTINCT ON (r.account_id) r.id, r.account_id, a.name, r.name
		 FROM automation_rules r JOIN accounts a ON a.id = r.account_id
		 WHERE r.actions::text LIKE '%reavaliar%'
		 ORDER BY r.account_id, r.created_at`)
	if err != nil {
		return err
	}
	type alvo struct {
		regraID, conta       uuid.UUID
		contaNome, regraNome string
	}
	var alvos []alvo
	for rows.Next() {
		var a alvo
		if err := rows.Scan(&a.regraID, &a.conta, &a.contaNome, &a.regraNome); err != nil {
			rows.Close()
			return err
		}
		alvos = append(alvos, a)
	}
	rows.Close()

	feitas := 0
	for _, a := range alvos {
		// Etapa de entrada = primeiro estágio do primeiro funil (menor sort). É a
		// "Incoming leads"/"Etapa de leads de entrada" onde o lead novo cai.
		var etapaID uuid.UUID
		var etapaNome, funilNome string
		err := db.QueryRow(ctx,
			`SELECT s.id, s.name, p.name FROM pipeline_stages s
			 JOIN pipelines p ON p.id = s.pipeline_id
			 WHERE s.account_id = $1 ORDER BY p.sort, s.sort LIMIT 1`, a.conta).Scan(&etapaID, &etapaNome, &funilNome)
		if err != nil {
			fmt.Printf("  [%s] SEM etapa de entrada (funil não sincronizado?) — pulada\n", a.contaNome)
			continue
		}

		conds := fmt.Sprintf(`[{"field":"etapa","operator":"eq","stage_id":"%s"}]`, etapaID)
		fmt.Printf("  [%s] regra %q → diária, condição etapa=%q (%s / id=%s), ação reavaliar_ficha_etapa\n",
			a.contaNome, a.regraNome, etapaNome, funilNome, etapaID)

		if gravar {
			_, err := db.Exec(ctx,
				`UPDATE automation_rules SET
				   trigger_desc = '{"trigger_type":"periodico","interval_minutes":1440}',
				   conditions = $1::jsonb,
				   actions = '[{"type":"reavaliar_ficha_etapa"}]'::jsonb,
				   active = true
				 WHERE id = $2`, conds, a.regraID)
			if err != nil {
				fmt.Printf("    FALHA ao recriar: %v\n", err)
				continue
			}
			fmt.Printf("    [RECRIADA] regra id=%s ativa\n", a.regraID)
		}
		feitas++
	}

	fmt.Printf("\n== %d conta(s) %s ==\n", feitas, map[bool]string{true: "recriadas", false: "no plano"}[gravar])
	if !gravar {
		fmt.Println("Foi dry-run. Confira a etapa de entrada de cada conta e rode com -recriar-revalidar -gravar.")
	}
	return nil
}

// diagnosticarEtapas lista as etapas da conta (funil → etapa, com o id local) —
// é o que preciso para condicionar a "Revalidar" a uma etapa específica.
func diagnosticarEtapas(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID) error {
	fmt.Printf("\n== Etapas da conta %s ==\n\n", conta)
	rows, err := db.Query(ctx,
		`SELECT p.name, s.name, s.id, s.sort
		 FROM pipeline_stages s JOIN pipelines p ON p.id = s.pipeline_id
		 WHERE s.account_id = $1 ORDER BY p.name, s.sort`, conta)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var funil, etapa string
		var id uuid.UUID
		var sort int32
		if err := rows.Scan(&funil, &etapa, &id, &sort); err != nil {
			return err
		}
		n++
		fmt.Printf("  [%s] %q → id=%s\n", funil, etapa, id)
	}
	if n == 0 {
		fmt.Println("nenhuma etapa (funil não sincronizado?)")
	}
	return nil
}

func corta(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// diagnosticarLead dumpa o estado de uma conversa (vínculo Kommo, etapa atual,
// IA ativa ou handoff) e as últimas mensagens — é o "por que o card deste lead
// não moveu?": mostra se a IA está de fato atuando e se o lead chegou a confirmar
// um agendamento concreto (o critério que libera o movimento). filtro no formato
// contaID:telefone. Não grava.
func diagnosticarLead(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID, tel string) error {
	suf := digitos(tel)
	if len(suf) > 8 {
		suf = suf[len(suf)-8:]
	}
	fmt.Printf("\n== Lead %s na conta %s (casando pelo sufixo %s) ==\n", tel, conta, suf)

	// A regra vigente: quais etapas o operador liberou (e em que funil cada uma
	// está). Sem isto não dá para dizer se o movimento respeitou a configuração.
	var tools []byte
	if err := db.QueryRow(ctx, `SELECT tools FROM ai_agents WHERE account_id = $1 LIMIT 1`, conta).Scan(&tools); err == nil {
		fmt.Printf("\n  REGRA VIGENTE — mover_card.allowed_stages: %s\n", liberacaoAtual(tools))
		var arr []map[string]any
		if json.Unmarshal(tools, &arr) == nil {
			for _, m := range arr {
				if nome, _ := m["name"].(string); nome == "mover_card" {
					fmt.Printf("  mover_card.enabled = %v\n", m["enabled"])
					etapas, _ := m["allowed_stages"].([]any)
					for _, e := range etapas {
						em, ok := e.(map[string]any)
						if !ok {
							continue
						}
						sid, _ := em["stage_id"].(string)
						var etapaNome, funilNome string
						if db.QueryRow(ctx, `SELECT s.name, p.name FROM pipeline_stages s
						     JOIN pipelines p ON p.id = s.pipeline_id WHERE s.id = $1`, sid).
							Scan(&etapaNome, &funilNome) == nil {
							fmt.Printf("    liberada: [%s] %q\n", funilNome, etapaNome)
						}
					}
				}
			}
		}
	}

	// Termo sem dígitos = busca por NOME (é como o operador se refere ao lead:
	// "a conversa do Gabriel"), com dígitos = sufixo de telefone.
	consulta := `SELECT id, external_lead_id, name, phone, funnel, stage, status, paused, human,
		        unread, last_message_at, created_at
		 FROM conversations
		 WHERE account_id = $1 AND regexp_replace(phone, '\D', '', 'g') LIKE $2
		 ORDER BY created_at`
	arg2 := "%" + suf
	if suf == "" {
		consulta = `SELECT id, external_lead_id, name, phone, funnel, stage, status, paused, human,
		        unread, last_message_at, created_at
		 FROM conversations
		 WHERE account_id = $1 AND name ILIKE $2
		 ORDER BY created_at`
		arg2 = "%" + strings.TrimSpace(tel) + "%"
		fmt.Printf("(buscando por NOME contendo %q)\n", strings.TrimSpace(tel))
	}
	rows, err := db.Query(ctx, consulta, conta, arg2)
	if err != nil {
		return err
	}
	type conv struct {
		id                    uuid.UUID
		lead                  *int64
		nome, tel, funil, etp string
		status                string
		paused, human         bool
		unread                int32
		ultima, criada        pgtype.Timestamptz
	}
	var convs []conv
	for rows.Next() {
		var c conv
		if err := rows.Scan(&c.id, &c.lead, &c.nome, &c.tel, &c.funil, &c.etp, &c.status,
			&c.paused, &c.human, &c.unread, &c.ultima, &c.criada); err != nil {
			rows.Close()
			return err
		}
		convs = append(convs, c)
	}
	rows.Close()

	if len(convs) == 0 {
		fmt.Println("nenhuma conversa com esse telefone nesta conta")
		return nil
	}

	for _, c := range convs {
		lead := "SEM vínculo Kommo"
		if c.lead != nil {
			lead = fmt.Sprintf("lead %d", *c.lead)
		}
		fmt.Printf("\n─── conversa %s ───\n", c.id)
		fmt.Printf("  %s | %q | tel=%s\n", lead, c.nome, c.tel)
		fmt.Printf("  funil=%q  etapa=%q  status=%q\n", c.funil, c.etp, c.status)
		fmt.Printf("  IA: paused=%v human=%v  (se human=true ou paused=true, o turno NÃO roda → não move)\n", c.paused, c.human)
		fmt.Printf("  unread=%d  última_msg=%s  criada=%s\n", c.unread, quando(c.ultima), quando(c.criada))

		mrows, err := db.Query(ctx,
			`SELECT direction, author, type, body, transcription, created_at
			 FROM messages WHERE conversation_id = $1 AND account_id = $2
			 ORDER BY created_at DESC LIMIT 25`, c.id, conta)
		if err != nil {
			return err
		}
		type msg struct {
			dir, autor, tipo, corpo, transc string
			t                               pgtype.Timestamptz
		}
		var msgs []msg
		for mrows.Next() {
			var m msg
			if err := mrows.Scan(&m.dir, &m.autor, &m.tipo, &m.corpo, &m.transc, &m.t); err != nil {
				mrows.Close()
				return err
			}
			msgs = append(msgs, m)
		}
		mrows.Close()

		fmt.Printf("  últimas %d mensagens (cronológico):\n", len(msgs))
		for i := len(msgs) - 1; i >= 0; i-- {
			m := msgs[i]
			txt := m.corpo
			if txt == "" {
				txt = m.transc
			}
			quem := "lead→"
			if m.dir == "out" || m.dir == "outbound" {
				quem = "←nós"
			}
			fmt.Printf("    [%s] %s (%s) %s\n", quando(m.t), quem, m.autor, corta(txt, 160))
		}
	}
	return nil
}

func quando(t pgtype.Timestamptz) string {
	if !t.Valid {
		return "—"
	}
	return t.Time.Format("02/01 15:04:05")
}

// resetarLead prepara um lead para o teste "lead novo": move o card de volta para
// a etapa de ENTRADA no Kommo e devolve o atendimento para a IA (human=false,
// status=ia). Assim, ao confirmar um agendamento, dá para ver a IA mover o card
// de novo — o card estava em "agendamento" e não havia o que mover. Não envia
// WhatsApp nenhum. Dry-run mostra o plano; -gravar aplica.
func resetarLead(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, conta uuid.UUID, tel string, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO o reset"
	}
	suf := digitos(tel)
	if len(suf) > 8 {
		suf = suf[len(suf)-8:]
	}
	fmt.Printf("\n== Resetar lead %s na conta %s para teste de lead novo — %s ==\n", tel, conta, modo)

	var convID uuid.UUID
	var lead *int64
	var etapaAtual, funil string
	err := db.QueryRow(ctx,
		`SELECT id, external_lead_id, stage, funnel FROM conversations
		 WHERE account_id = $1 AND regexp_replace(phone, '\D', '', 'g') LIKE $2
		 ORDER BY created_at DESC LIMIT 1`, conta, "%"+suf).Scan(&convID, &lead, &etapaAtual, &funil)
	if err != nil {
		return fmt.Errorf("conversa não encontrada: %w", err)
	}

	// Etapa de entrada do MESMO funil do lead (o Kommo recusa mover um card para
	// um status de outro pipeline sem o pipeline_id — daí usar o funil da conversa).
	var entradaNome string
	var entradaExt *int64
	if err := db.QueryRow(ctx,
		`SELECT s.name, s.external_id FROM pipeline_stages s
		 JOIN pipelines p ON p.id = s.pipeline_id
		 WHERE s.account_id = $1 AND p.name = $2 ORDER BY s.sort LIMIT 1`, conta, funil).Scan(&entradaNome, &entradaExt); err != nil {
		return fmt.Errorf("etapa de entrada do funil %q não encontrada: %w", funil, err)
	}

	leadStr := "SEM vínculo Kommo"
	if lead != nil {
		leadStr = fmt.Sprintf("%d", *lead)
	}
	fmt.Printf("  conversa=%s lead=%s funil=%q\n", convID, leadStr, funil)
	fmt.Printf("  etapa: %q → %q (entrada do mesmo funil, ext=%v)\n", etapaAtual, entradaNome, deref64(entradaExt))
	fmt.Printf("  IA: será reativada (human=false, status=ia)\n")

	if !gravar {
		fmt.Println("\nFoi dry-run. Rode com -gravar para aplicar.")
		return nil
	}

	// 1) Move o card no Kommo para a entrada.
	if lead != nil && entradaExt != nil {
		dados, err := credenciais.Kommo(ctx, conta)
		if err != nil {
			fmt.Printf("  SEM credencial do Kommo (%v) — não moveu o card, só reativa a IA\n", err)
		} else {
			kc := fabrica(dados.Subdominio, dados.Token, conta.String())
			if err := kc.MoverCard(ctx, *lead, *entradaExt); err != nil {
				fmt.Printf("  FALHA ao mover o card no Kommo: %v\n", err)
			} else {
				fmt.Printf("  [OK] card %d movido para %q no Kommo\n", *lead, entradaNome)
			}
		}
	}

	// 2) Alinha a conversa: etapa de entrada + IA no volante.
	if _, err := db.Exec(ctx,
		`UPDATE conversations SET stage = $1, human = false, paused = false, status = 'ia'
		 WHERE id = $2 AND account_id = $3`, entradaNome, convID, conta); err != nil {
		return fmt.Errorf("falha ao reativar a conversa: %w", err)
	}
	fmt.Printf("  [OK] conversa %s reativada (IA no volante), etapa=%q\n", convID, entradaNome)
	fmt.Println("\nPronto. Mande a mensagem de teste desse número confirmando um agendamento (ex.: \"posso levar quinta às 14h?\") e acompanhe o log \"IA moveu card\".")
	return nil
}

func deref64(p *int64) any {
	if p == nil {
		return "nil"
	}
	return *p
}

// leadRevertido é um card que a reavaliação diária (reavaliar_ficha_etapa)
// empurrou pro funil de testes por engano: entre 19/08 11:21 e 22/08 11:56 a
// única etapa liberada em mover_card apontava pra lá (allowed_stages errado).
// EtapaOrigem é a etapa de onde cada um saiu ANTES do movimento errado — achado
// cruzando automation_runs com os logs do tick (campo "de").
type leadRevertido struct {
	Conversa    uuid.UUID
	Lead        int64
	EtapaOrigem string
}

var leadsParaReverterDoFunilTeste = []leadRevertido{
	{Conversa: uuid.MustParse("8e6a3398-f06c-4eef-81ae-712123e2b09e"), Lead: 22771192, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("b759a5df-05c8-4524-aded-29e1683a48fd"), Lead: 22772478, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("b25b1f2c-01e7-4343-b792-b50cf1031e73"), Lead: 22772644, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("577a6697-4aa5-4988-ad93-483bd8bd848c"), Lead: 22772750, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("da25f8c2-5715-4afb-990c-69794c11d2a8"), Lead: 22773322, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("74efcba3-fb36-4de2-a186-ea227eb8a00e"), Lead: 22773640, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("b85f6b10-8ecd-4479-8230-0c4dbeb5f580"), Lead: 22773710, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("a6899348-27e1-446c-b8f5-fad325ff1e3d"), Lead: 22773816, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("94aa721a-55a3-4fc9-b1a0-0015758355e5"), Lead: 22773856, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("618ba1d6-7106-4048-942a-d6a6a7cf31c2"), Lead: 22773956, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("5dd62e77-709e-443b-ba74-e4f13e208d80"), Lead: 22774334, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("87a40219-08ab-48aa-b618-b57e5a1b34f3"), Lead: 22774340, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("a63d93a0-c621-4f51-83bf-a85e291442ec"), Lead: 22776296, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("f579e293-7ee0-46f4-8c20-91c6160d8bde"), Lead: 22777550, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("aae32028-f6bc-4dd1-8369-ec09c499a6e5"), Lead: 22780774, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("b7077537-6cff-4792-8d7c-d2c63d0eae24"), Lead: 22781078, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("51a077dd-6447-48ef-b52a-51e3fff249d1"), Lead: 22781780, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("655416bd-104c-48d7-ab29-91029351a76b"), Lead: 22781930, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("e118a7c1-84eb-49ae-96f2-3ad79fd4bb69"), Lead: 22784456, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("0f69bf1b-11db-494a-be62-9885461c4e17"), Lead: 22784466, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("44e6cb02-7448-4949-9818-65c6a2737923"), Lead: 22784652, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("93f906f9-695d-4d59-bf04-fc08f7e39390"), Lead: 22788042, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("ff3d44c3-3589-4319-af9d-eb7f3f31d951"), Lead: 22794118, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("7e89a3b7-a03c-4fd9-a794-86db83ca331d"), Lead: 22795982, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("79f8e178-a5a9-46c4-95b4-bceff2c0f161"), Lead: 22796336, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("b915b701-306c-4f40-9fed-583cf358ac48"), Lead: 22796638, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("e25a9beb-f9d0-4c16-a793-a96bfb29d29d"), Lead: 22796652, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("59611c1c-c590-4d28-a690-63261d9d346d"), Lead: 19499162, EtapaOrigem: "Contato inicial Ligação"},
	{Conversa: uuid.MustParse("776e054a-7427-47c0-bbe8-6d24a1f7d358"), Lead: 22801410, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("fe25bb8a-60d2-4851-b8a9-5b7e5a8a05ea"), Lead: 22801418, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("3a6c6f01-d747-455a-8025-bd354af52f0f"), Lead: 22802418, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("f8bf0448-cc60-45df-b8b5-38aa72fea7fb"), Lead: 22802466, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("7e4bcb5e-8f1e-4761-b195-4a94941a48bc"), Lead: 22802778, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("b6149c16-11c0-44e3-9f98-e802f4343534"), Lead: 22802910, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("485dfbeb-d9d2-4f6a-86f9-1eae1999517f"), Lead: 22805140, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("998e9dcf-ceaf-4f91-a928-735af406d8a8"), Lead: 22805392, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("2839fe04-9333-4e47-90b4-2f45133084b3"), Lead: 18460744, EtapaOrigem: "Follow triagem"},
	{Conversa: uuid.MustParse("962369f9-ad84-45f2-b5b9-c869b808749e"), Lead: 22805580, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("69366dee-5380-4b60-9a13-e6d6586ed113"), Lead: 19605666, EtapaOrigem: "Follow triagem"},
	{Conversa: uuid.MustParse("dcb3bc88-45bf-4c91-9809-cfb65f772b7a"), Lead: 22806946, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("cc0f59c1-ad8c-48f7-a239-c6f7c351fb35"), Lead: 22807576, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("57fe7ae4-54a8-4bc9-9882-20025acef1eb"), Lead: 22808244, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("ede4ebfc-7f9f-4815-981b-ab34a91f684e"), Lead: 22808510, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("81d9b053-39a5-441d-8656-cc3c1a7c84b2"), Lead: 22808524, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("416da95d-0995-4b2e-8f44-79bfc25426e0"), Lead: 22808706, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("ed97f44b-8613-49b3-a5ac-dc698eae2068"), Lead: 22809018, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("91432883-e639-4d88-9f13-030f0ef521fb"), Lead: 22809318, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("c259abb4-ebc4-4107-9b1b-c7378f036a10"), Lead: 22809434, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("150d8e99-481a-4121-ae9e-c0fee415f9db"), Lead: 22809444, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("06165236-acd4-4cb7-90f4-4635e36c2e83"), Lead: 22815618, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("9fcd5fd5-7279-4db0-ab81-9480526b3943"), Lead: 22815756, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("3405a2f4-c418-4cae-8452-32facf2039c5"), Lead: 22817082, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("58beb573-778f-4db3-91f5-6a925f5cd75e"), Lead: 22820314, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("6a7d84ed-047e-4bca-9e0a-9bc85fb65bbf"), Lead: 22185588, EtapaOrigem: "Follow triagem"},
	{Conversa: uuid.MustParse("ce5a9485-421c-4a52-b4d3-ca2d43e5c0fc"), Lead: 22823210, EtapaOrigem: "Incoming leads"},
	{Conversa: uuid.MustParse("0f523ae5-5a19-401a-a352-ab2f40768709"), Lead: 22824728, EtapaOrigem: "Incoming leads"},
}

// reverterFunilTeste devolve ao Terra Nobre os leads que a reavaliação diária
// arrastou pro funil de testes. Cada lead volta para a etapa em que estava
// ANTES do movimento errado — não para uma etapa fixa —, porque 3 deles já
// tinham avançado bem além da entrada (até "Follow triagem"), e devolver todos
// pra "Incoming leads" perderia esse progresso de verdade.
//
// Só mexe no Kommo. O espelho local (conversations.stage) não precisa de
// UPDATE: aplicarEtapaExtraida nunca escreveu nele depois de mover — o campo
// ficou parado no valor de ANTES do bug, que é justamente o valor certo agora.
func reverterFunilTeste(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, gravar bool) error {
	contaID := uuid.MustParse("9eb7497b-0750-4cd5-9013-e556f86f514d")

	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO"
	}
	fmt.Printf("\n== Reverter %d leads do funil de testes — %s ==\n", len(leadsParaReverterDoFunilTeste), modo)

	nomes := map[string]bool{}
	for _, l := range leadsParaReverterDoFunilTeste {
		nomes[l.EtapaOrigem] = true
	}
	externoDaEtapa := map[string]int64{}
	for nome := range nomes {
		var ext *int64
		if err := db.QueryRow(ctx,
			`SELECT s.external_id FROM pipeline_stages s
			 JOIN pipelines p ON p.id = s.pipeline_id
			 WHERE s.account_id = $1 AND p.name = 'Terra Nobre' AND s.name = $2`,
			contaID, nome).Scan(&ext); err != nil {
			return fmt.Errorf("etapa %q não encontrada: %w", nome, err)
		}
		if ext == nil {
			return fmt.Errorf("etapa %q ainda não sincronizada com o Kommo (sem external_id)", nome)
		}
		externoDaEtapa[nome] = *ext
		fmt.Printf("  etapa de destino %q → external_id=%d\n", nome, *ext)
	}

	if !gravar {
		for _, l := range leadsParaReverterDoFunilTeste {
			fmt.Printf("  [dry-run] card %d (conversa %s) → %q (ext=%d)\n",
				l.Lead, l.Conversa, l.EtapaOrigem, externoDaEtapa[l.EtapaOrigem])
		}
		fmt.Println("\nFoi dry-run. Rode com -gravar para aplicar de verdade.")
		return nil
	}

	dados, err := credenciais.Kommo(ctx, contaID)
	if err != nil {
		return fmt.Errorf("credencial do Kommo: %w", err)
	}
	kc := fabrica(dados.Subdominio, dados.Token, contaID.String())

	ok, falhas := 0, 0
	for _, l := range leadsParaReverterDoFunilTeste {
		ext := externoDaEtapa[l.EtapaOrigem]
		if err := kc.MoverCard(ctx, l.Lead, ext); err != nil {
			fmt.Printf("  [FALHA] card %d → %q: %v\n", l.Lead, l.EtapaOrigem, err)
			falhas++
			continue
		}
		fmt.Printf("  [OK] card %d → %q\n", l.Lead, l.EtapaOrigem)
		ok++
		time.Sleep(150 * time.Millisecond) // orçamento do Kommo é de ~7 req/s
	}

	fmt.Printf("\n%d revertido(s), %d falha(s), de %d.\n", ok, falhas, len(leadsParaReverterDoFunilTeste))
	if falhas > 0 {
		return fmt.Errorf("%d card(s) não puderam ser revertidos — veja o log acima", falhas)
	}
	return nil
}

// transcreverAudiosPendentes reprocessa as notas de voz sem transcrição das
// últimas N horas — o retroativo do período em que o download da mídia falhava
// e todo áudio ficava mudo para a IA. Dry-run só conta (transcrever custa
// Whisper); -gravar transcreve e grava.
func transcreverAudiosPendentes(ctx context.Context, db *pgxpool.Pool, motor *handlers.Servidor, contaFiltro string, horas int, gravar bool) error {
	modo := "DRY-RUN (só conta, não gasta Whisper)"
	if gravar {
		modo = "GRAVANDO (baixa e transcreve)"
	}
	desde := time.Now().Add(-time.Duration(horas) * time.Hour)
	fmt.Printf("\n== Transcrever áudios pendentes desde %s — %s ==\n", desde.Format("02/01 15:04"), modo)

	q := `SELECT id, name FROM accounts ORDER BY name`
	args := []any{}
	if contaFiltro != "" {
		id, err := uuid.Parse(contaFiltro)
		if err != nil {
			return fmt.Errorf("id de conta inválido em -conta: %w", err)
		}
		q = `SELECT id, name FROM accounts WHERE id = $1`
		args = append(args, id)
	}
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()

	totalPend, totalOK, totalFalha := 0, 0, 0
	for _, c := range contas {
		pend, feitas, falhas, err := motor.TranscreverAudiosPendentes(ctx, c.id, desde, 500, gravar)
		if err != nil {
			fmt.Printf("  %s: ERRO %v\n", c.nome, err)
			continue
		}
		if pend == 0 {
			continue
		}
		fmt.Printf("  %s: %d pendente(s), %d transcrita(s), %d falha(s)\n", c.nome, pend, feitas, falhas)
		totalPend += pend
		totalOK += feitas
		totalFalha += falhas
	}
	fmt.Printf("\nTotal: %d pendente(s), %d transcrita(s), %d falha(s).\n", totalPend, totalOK, totalFalha)
	if !gravar && totalPend > 0 {
		fmt.Println("Foi dry-run. Rode com -gravar para transcrever de verdade.")
	}
	return nil
}

// adotarEtapasNoSolo é o backfill do CRM nativo: conta sem Kommo que criou
// funil ganha as conversas antigas adotadas na primeira etapa — sem isso o
// quadro nasceria vazio e só mensagens novas entrariam no funil.
func adotarEtapasNoSolo(ctx context.Context, db *pgxpool.Pool, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO"
	}
	fmt.Printf("\n== Adotar conversas sem etapa no CRM nativo — %s ==\n", modo)

	rows, err := db.Query(ctx, `
		SELECT a.id, a.name, p.name, s.name
		FROM accounts a
		JOIN LATERAL (
			SELECT s.name, p.name AS pname
			FROM pipeline_stages s JOIN pipelines p ON p.id = s.pipeline_id
			WHERE s.account_id = a.id
			ORDER BY p.sort, p.id, s.sort, s.id LIMIT 1
		) prim ON true
		JOIN pipelines p ON p.account_id = a.id AND p.name = prim.pname
		JOIN pipeline_stages s ON s.pipeline_id = p.id AND s.name = prim.name
		WHERE a.subdomain = ''`)
	if err != nil {
		return err
	}
	type alvo struct {
		conta              uuid.UUID
		nome, funil, etapa string
	}
	var alvos []alvo
	for rows.Next() {
		var a alvo
		if err := rows.Scan(&a.conta, &a.nome, &a.funil, &a.etapa); err != nil {
			rows.Close()
			return err
		}
		alvos = append(alvos, a)
	}
	rows.Close()
	if len(alvos) == 0 {
		fmt.Println("nenhuma conta solo com funil criado")
		return nil
	}

	for _, a := range alvos {
		if !gravar {
			var n int
			_ = db.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1 AND stage=''`, a.conta).Scan(&n)
			fmt.Printf("  [dry-run] [%s] %d conversa(s) sem etapa → [%s] %q\n", a.nome, n, a.funil, a.etapa)
			continue
		}
		tag, err := db.Exec(ctx, `UPDATE conversations SET funnel=$1, stage=$2 WHERE account_id=$3 AND stage=''`,
			a.funil, a.etapa, a.conta)
		if err != nil {
			fmt.Printf("  [%s] FALHA: %v\n", a.nome, err)
			continue
		}
		fmt.Printf("  [%s] %d conversa(s) adotada(s) em [%s] %q\n", a.nome, tag.RowsAffected(), a.funil, a.etapa)
	}
	if !gravar {
		fmt.Println("Foi dry-run. Rode com -gravar para aplicar.")
	}
	return nil
}

// conferirWebhooks pergunta ao servidor uazapi, número a número, para onde a
// instância entrega os webhooks. É a resposta definitiva de "a mensagem tem
// para onde chegar?" — o registro mora no servidor DELES, e olhar só o nosso
// banco não prova nada. Só leitura.
func conferirWebhooks(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, log *slog.Logger) error {
	fmt.Printf("\n== Conferir webhooks no uazapi ==\n")

	rows, err := db.Query(ctx,
		`SELECT wi.account_id, a.name, wi.name, wi.token_ref, wi.status
		 FROM whatsapp_instances wi JOIN accounts a ON a.id = wi.account_id ORDER BY a.name, wi.name`)
	if err != nil {
		return err
	}
	type linha struct {
		conta         uuid.UUID
		contaNome     string
		nome, ref, st string
	}
	var linhas []linha
	for rows.Next() {
		var l linha
		if err := rows.Scan(&l.conta, &l.contaNome, &l.nome, &l.ref, &l.st); err != nil {
			rows.Close()
			return err
		}
		linhas = append(linhas, l)
	}
	rows.Close()
	if len(linhas) == 0 {
		fmt.Println("nenhum número cadastrado")
		return nil
	}

	prov := uazapi.New(log)
	for _, l := range linhas {
		dados, err := credenciais.Uazapi(ctx, l.conta)
		if err != nil {
			fmt.Printf("  [%s/%s] conta sem servidor uazapi configurado\n", l.contaNome, l.nome)
			continue
		}
		token, err := credenciais.AbrirRef(l.ref)
		if err != nil {
			fmt.Printf("  [%s/%s] token da instância ilegível: %v\n", l.contaNome, l.nome, err)
			continue
		}
		creds := conversation.Credenciais{ContaID: l.conta.String(), URLServidor: dados.URL,
			AdminToken: dados.AdminToken, InstanceToken: token}
		hooks, err := prov.ConsultarWebhook(ctx, creds)
		if err != nil {
			fmt.Printf("  [%s/%s] (%s) FALHA ao consultar: %v\n", l.contaNome, l.nome, l.st, err)
			continue
		}
		if len(hooks) == 0 {
			fmt.Printf("  [%s/%s] (%s) NENHUM webhook registrado — mensagem não tem para onde ir\n", l.contaNome, l.nome, l.st)
			continue
		}
		for _, h := range hooks {
			fmt.Printf("  [%s/%s] (%s) url=%s ativo=%v eventos=%s\n",
				l.contaNome, l.nome, l.st, h.URL, h.Ativo, strings.Join(h.Eventos, ","))
		}
	}
	return nil
}

// repontarWebhooks conserta o destino: todo número cujo webhook registrado no
// uazapi não aponte para a base dada é re-registrado com a URL certa. O caso
// que motivou: registro feito com a URL http do ELB — o ALB responde 301 e o
// provedor segue o redirect trocando POST por GET, e a mensagem morre num 405.
func repontarWebhooks(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, log *slog.Logger, base string, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO"
	}
	base = strings.TrimRight(base, "/")
	fmt.Printf("\n== Repontar webhooks para %s — %s ==\n", base, modo)

	rows, err := db.Query(ctx,
		`SELECT wi.account_id, a.name, wi.name, wi.token_ref
		 FROM whatsapp_instances wi JOIN accounts a ON a.id = wi.account_id ORDER BY a.name, wi.name`)
	if err != nil {
		return err
	}
	type linha struct {
		conta     uuid.UUID
		contaNome string
		nome, ref string
	}
	var linhas []linha
	for rows.Next() {
		var l linha
		if err := rows.Scan(&l.conta, &l.contaNome, &l.nome, &l.ref); err != nil {
			rows.Close()
			return err
		}
		linhas = append(linhas, l)
	}
	rows.Close()

	prov := uazapi.New(log)
	for _, l := range linhas {
		dados, err := credenciais.Uazapi(ctx, l.conta)
		if err != nil {
			continue
		}
		token, err := credenciais.AbrirRef(l.ref)
		if err != nil {
			fmt.Printf("  [%s/%s] token ilegível: %v\n", l.contaNome, l.nome, err)
			continue
		}
		creds := conversation.Credenciais{ContaID: l.conta.String(), URLServidor: dados.URL,
			AdminToken: dados.AdminToken, InstanceToken: token}
		alvo := base + "/webhooks/whatsapp/" + l.conta.String()

		hooks, err := prov.ConsultarWebhook(ctx, creds)
		if err != nil {
			fmt.Printf("  [%s/%s] FALHA ao consultar: %v\n", l.contaNome, l.nome, err)
			continue
		}
		certo := false
		for _, h := range hooks {
			if h.URL == alvo && h.Ativo {
				certo = true
			}
		}
		if certo {
			fmt.Printf("  [%s/%s] já aponta certo\n", l.contaNome, l.nome)
			continue
		}
		if !gravar {
			fmt.Printf("  [dry-run] [%s/%s] repontaria para %s\n", l.contaNome, l.nome, alvo)
			continue
		}
		if err := prov.RegistrarWebhook(ctx, creds, alvo, ""); err != nil {
			fmt.Printf("  [%s/%s] FALHA ao registrar: %v\n", l.contaNome, l.nome, err)
			continue
		}
		fmt.Printf("  [%s/%s] repontado para %s\n", l.contaNome, l.nome, alvo)
	}
	if !gravar {
		fmt.Println("Foi dry-run. Rode com -gravar para aplicar.")
	}
	return nil
}

// testarMCP prova o catálogo de produtos externo de ponta a ponta, para cada
// conta com servidor conectado: o mesmo aperto de mão, a mesma escolha de
// ferramenta e a mesma busca que o agente faz na conversa. Só leitura — nada
// é gravado em lugar nenhum.
func testarMCP(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, log *slog.Logger, consulta, filtros string) error {
	fmt.Printf("\n== Testar catálogo MCP — consulta %q, filtros %s ==\n", consulta, filtros)
	argumentos := map[string]any{}
	if strings.TrimSpace(filtros) != "" {
		if err := json.Unmarshal([]byte(filtros), &argumentos); err != nil {
			return fmt.Errorf("-filtros não é um objeto JSON: %w", err)
		}
	}
	if consulta != "" {
		argumentos["consulta"] = consulta
	}
	bruto, _ := json.Marshal(argumentos)

	rows, err := db.Query(ctx,
		`SELECT c.account_id, a.name FROM credentials c JOIN accounts a ON a.id = c.account_id
		 WHERE c.kind = 'mcp_produtos_url' ORDER BY a.name`)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()
	if len(contas) == 0 {
		fmt.Println("nenhuma conta com servidor MCP conectado")
		return nil
	}

	fabricaMCP := mcp.New(log)
	for _, c := range contas {
		dados, err := credenciais.MCPProdutos(ctx, c.id)
		if err != nil {
			fmt.Printf("  [%s] credencial ilegível: %v\n", c.nome, err)
			continue
		}
		// Só esquema+host no log — o caminho da URL pode carregar a chave.
		if u, err := url.Parse(dados.URL); err == nil {
			fmt.Printf("  [%s] servidor %s://%s (token: %v)\n", c.nome, u.Scheme, u.Host, dados.Token != "")
		}
		catalogo := fabricaMCP(dados.URL, dados.Token)

		passoCtx, cancelar := context.WithTimeout(ctx, 30*time.Second)
		todas, escolhida, err := catalogo.Ferramentas(passoCtx)
		cancelar()
		if err != nil {
			fmt.Printf("  [%s] FALHA na negociação: %v\n", c.nome, err)
			continue
		}
		fmt.Printf("  [%s] ferramentas anunciadas: %s | escolhida: %q\n", c.nome, strings.Join(todas, ", "), escolhida)

		// O que o modelo vai ver: os parâmetros da busca e a ferramenta de
		// detalhe, como o turno os monta a partir do servidor.
		passoCtx, cancelar = context.WithTimeout(ctx, 30*time.Second)
		desc, err := catalogo.Descrever(passoCtx)
		cancelar()
		if err != nil {
			fmt.Printf("  [%s] FALHA ao descrever: %v\n", c.nome, err)
		} else {
			fmt.Printf("  [%s] parâmetros da busca para o modelo: %s\n", c.nome, desc.Busca.Esquema)
			if desc.Detalhe != nil {
				fmt.Printf("  [%s] detalhe: %q com %s\n", c.nome, desc.Detalhe.Nome, desc.Detalhe.Esquema)
			} else {
				fmt.Printf("  [%s] detalhe: o servidor não oferece\n", c.nome)
			}
		}

		if len(argumentos) == 0 {
			continue
		}
		passoCtx, cancelar = context.WithTimeout(ctx, 30*time.Second)
		resultado, descartados, err := catalogo.Buscar(passoCtx, bruto)
		cancelar()
		if len(descartados) > 0 {
			fmt.Printf("  [%s] filtros recusados pelo esquema: %s\n", c.nome, strings.Join(descartados, "; "))
		}
		if err != nil {
			fmt.Printf("  [%s] FALHA na busca: %v\n", c.nome, err)
			continue
		}
		fmt.Printf("  [%s] resultado da busca %s:\n---\n%s\n---\n", c.nome, bruto, resultado)
	}
	return nil
}

// ressincronizarEtapas alinha o funil/etapa gravados na conversa com a etapa
// REAL do card no Kommo, conversa a conversa. É a defasagem que fazia condição
// de etapa casar errado: a regra '2h sem resposta' com a condição CERTA seguia
// tentando demover cards da frente do funil porque a conversa dizia "Incoming
// leads" e o card, no CRM, estava em ATENDIMENTO — as travas seguravam o
// movimento, mas cada tentativa virava ruído no histórico da regra.
//
// Uma leitura ao CRM por conversa vinculada, com pausa — o orçamento do Kommo
// é de ~7 req/s e isto não tem pressa.
func ressincronizarEtapas(ctx context.Context, db *pgxpool.Pool, motor *handlers.Servidor, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, contaFiltro string, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO"
	}
	fmt.Printf("\n== Ressincronizar funil/etapa das conversas com o CRM — %s ==\n", modo)

	q := `SELECT id, name FROM accounts ORDER BY name`
	args := []any{}
	if contaFiltro != "" {
		id, err := uuid.Parse(contaFiltro)
		if err != nil {
			return fmt.Errorf("id de conta inválido em -conta: %w", err)
		}
		q = `SELECT id, name FROM accounts WHERE id = $1`
		args = append(args, id)
	}
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()

	totalConf, totalDiv, totalSemCRM := 0, 0, 0
	for _, c := range contas {
		dados, err := credenciais.Kommo(ctx, c.id)
		if err != nil {
			continue // conta sem Kommo (solo): não há o que ressincronizar
		}
		kc := fabrica(dados.Subdominio, dados.Token, c.id.String())

		crows, err := db.Query(ctx,
			`SELECT id, external_lead_id, funnel, stage FROM conversations
			 WHERE account_id = $1 AND external_lead_id IS NOT NULL
			 ORDER BY last_message_at DESC LIMIT 2000`, c.id)
		if err != nil {
			fmt.Printf("  [%s] falha ao listar conversas: %v\n", c.nome, err)
			continue
		}
		type convLinha struct {
			id           uuid.UUID
			lead         int64
			funil, etapa string
		}
		var convs []convLinha
		for crows.Next() {
			var l convLinha
			if err := crows.Scan(&l.id, &l.lead, &l.funil, &l.etapa); err != nil {
				crows.Close()
				return err
			}
			convs = append(convs, l)
		}
		crows.Close()

		conf, div, semCRM := 0, 0, 0
		for _, l := range convs {
			funilReal, etapaReal, ok := motor.EtapaDoCard(ctx, c.id, kc, l.lead)
			// A pausa acompanha a LEITURA, não só a correção: é a ida ao CRM que
			// consome o orçamento de ~7 req/s, e ela acontece para toda conversa.
			time.Sleep(150 * time.Millisecond)
			if !ok {
				semCRM++
				continue
			}
			if funilReal == l.funil && etapaReal == l.etapa {
				conf++
				continue
			}
			div++
			if !gravar {
				if div <= 25 {
					fmt.Printf("  [dry-run] conversa %s (card %d): [%s] %q → [%s] %q\n",
						l.id, l.lead, l.funil, l.etapa, funilReal, etapaReal)
				}
			} else {
				if _, err := db.Exec(ctx,
					`UPDATE conversations SET funnel = $1, stage = $2 WHERE id = $3 AND account_id = $4`,
					funilReal, etapaReal, l.id, c.id); err != nil {
					fmt.Printf("  [FALHA] conversa %s: %v\n", l.id, err)
					continue
				}
			}
		}
		fmt.Printf("  [%s] %d conversa(s) com card: %d em dia, %d divergentes%s, %d sem resposta do CRM\n",
			c.nome, len(convs), conf, div, map[bool]string{true: " (corrigidas)", false: ""}[gravar], semCRM)
		totalConf += conf
		totalDiv += div
		totalSemCRM += semCRM
	}
	fmt.Printf("\nTotal: %d em dia, %d divergentes, %d sem resposta do CRM.\n", totalConf, totalDiv, totalSemCRM)
	if !gravar && totalDiv > 0 {
		fmt.Println("Foi dry-run. Rode com -gravar para corrigir de verdade.")
	}
	return nil
}

// restaurarContatoInicial desfaz o estrago da automação "mover para contato
// inicial caso nao responda": religada em 25/08 sem nenhuma condição, ela
// arrastou 496 cards de qualquer etapa (visita agendada, desqualificado,
// Follow triagem…) para "Contato inicial Ligação" a cada 2h de silêncio.
//
// A lista não é fixa: deriva do cruzamento automation_runs × webhook_events —
// o webhook de status do Kommo carrega old_status_id, a etapa de onde o card
// saiu na PRIMEIRA vez que a regra o moveu, que é a posição pré-bagunça.
//
// Três travas, na ordem:
//   - origem no funil de testes: mantido onde está (restaurar para lá
//     repoluiria o funil que acabamos de limpar);
//   - origem "Incoming leads": mantido (o Kommo recusa essa etapa via API —
//     NotSupportedChoice, comprovado na reversão de 22/08);
//   - o card só é movido se AINDA estiver em "Contato inicial Ligação" agora:
//     se um humano já o reposicionou, o trabalho dele não é desfeito.
func restaurarContatoInicial(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, gravar bool) error {
	contaID := uuid.MustParse("9eb7497b-0750-4cd5-9013-e556f86f514d")
	const (
		destinoContatoInicial = int64(99333691) // Terra Nobre › Contato inicial Ligação
		etapaIncomingLeads    = "99333687"      // Terra Nobre › Incoming leads
		regraID               = "62f35537-61cd-418f-88d8-ee2fb604c7a4"
	)

	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO no Kommo"
	}
	fmt.Printf("\n== Restaurar cards arrastados para Contato inicial Ligação — %s ==\n", modo)

	rows, err := db.Query(ctx, `
		WITH primeiras AS (
		  SELECT DISTINCT ON ((regexp_match(a.result,'card (\d+) movido'))[1])
		    (regexp_match(a.result,'card (\d+) movido'))[1] AS card,
		    a.lead_label,
		    a.created_at,
		    (SELECT w.payload->>'leads[status][0][old_status_id]'
		       FROM webhook_events w
		      WHERE w.account_id = a.account_id AND w.source = 'kommo'
		        AND w.payload->>'leads[status][0][id]' = (regexp_match(a.result,'card (\d+) movido'))[1]
		        AND w.payload->>'leads[status][0][status_id]' = '99333691'
		        AND w.created_at BETWEEN a.created_at - interval '2 minutes' AND a.created_at + interval '5 minutes'
		      ORDER BY w.created_at LIMIT 1) AS de_status
		  FROM automation_runs a
		  WHERE a.rule_id = $1 AND a.account_id = $2 AND a.result ILIKE '%movido%'
		  ORDER BY (regexp_match(a.result,'card (\d+) movido'))[1], a.created_at
		)
		SELECT p.card, p.lead_label, p.de_status, s.name, pl.name
		FROM primeiras p
		JOIN pipeline_stages s ON s.account_id = $2 AND s.external_id::text = p.de_status
		JOIN pipelines pl ON pl.id = s.pipeline_id
		WHERE p.de_status IS NOT NULL AND p.de_status <> '99333691'
		ORDER BY p.created_at`, regraID, contaID)
	if err != nil {
		return err
	}
	type alvo struct {
		card      int64
		lead      string
		deStatus  string
		etapaNome string
		funilNome string
	}
	var alvos []alvo
	for rows.Next() {
		var cardStr string
		var a alvo
		if err := rows.Scan(&cardStr, &a.lead, &a.deStatus, &a.etapaNome, &a.funilNome); err != nil {
			rows.Close()
			return err
		}
		a.card, _ = strconv.ParseInt(cardStr, 10, 64)
		if a.card != 0 {
			alvos = append(alvos, a)
		}
	}
	rows.Close()

	var restaurar []alvo
	mantidosTeste, mantidosIncoming := 0, 0
	for _, a := range alvos {
		switch {
		case a.funilNome == "funil teste":
			mantidosTeste++
		case a.deStatus == etapaIncomingLeads:
			mantidosIncoming++
		default:
			restaurar = append(restaurar, a)
		}
	}
	fmt.Printf("  %d card(s) com origem conhecida; %d a restaurar\n", len(alvos), len(restaurar))
	fmt.Printf("  mantidos: %d (origem no funil de testes), %d (origem Incoming leads, o Kommo recusa via API)\n",
		mantidosTeste, mantidosIncoming)

	if !gravar {
		for _, a := range restaurar {
			fmt.Printf("  [dry-run] card %d (%s) → %q (ext=%s)\n", a.card, a.lead, a.etapaNome, a.deStatus)
		}
		fmt.Println("\nFoi dry-run. Rode com -gravar para aplicar de verdade.")
		return nil
	}

	dados, err := credenciais.Kommo(ctx, contaID)
	if err != nil {
		return fmt.Errorf("credencial do Kommo: %w", err)
	}
	kc := fabrica(dados.Subdominio, dados.Token, contaID.String())

	ok, reposicionados, falhas := 0, 0, 0
	for _, a := range restaurar {
		lead, err := kc.LeadPorID(ctx, a.card)
		if err != nil {
			fmt.Printf("  [FALHA] card %d: não li o estado atual: %v\n", a.card, err)
			falhas++
			continue
		}
		if lead.EtapaExternaID != destinoContatoInicial {
			// Alguém já reposicionou este lead depois da bagunça — o trabalho
			// humano fica.
			reposicionados++
			continue
		}
		ext, _ := strconv.ParseInt(a.deStatus, 10, 64)
		if err := kc.MoverCard(ctx, a.card, ext); err != nil {
			fmt.Printf("  [FALHA] card %d → %q: %v\n", a.card, a.etapaNome, err)
			falhas++
			continue
		}
		fmt.Printf("  [OK] card %d (%s) → %q\n", a.card, a.lead, a.etapaNome)
		ok++
		time.Sleep(150 * time.Millisecond) // orçamento do Kommo é de ~7 req/s
	}

	fmt.Printf("\n%d restaurado(s), %d mantido(s) por reposicionamento humano, %d falha(s), de %d candidatos.\n",
		ok, reposicionados, falhas, len(restaurar))
	if falhas > 0 {
		return fmt.Errorf("%d card(s) falharam — veja o log acima", falhas)
	}
	return nil
}

// definirFunilPrincipal marca um funil como o padrão da conta no Kommo. É a
// correção de raiz do lead que nasce no funil errado: o Kommo manda todo lead
// criado sem funil explícito para o principal — inclusive os que o próprio
// Kommo cria por conta própria (formulário, anúncio, integração nativa), que
// não passam pelo nosso CriarLead. Achado no caso do Marcio Santos: "funil
// teste" (sort=1) estava na frente de "Terra Nobre" (sort=2) desde a
// sincronização inicial, e 38 leads novos nasceram lá entre 19/08 e 22/08.
func definirFunilPrincipal(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, conta uuid.UUID, funilExternoID int64, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO"
	}

	var nome string
	if err := db.QueryRow(ctx,
		`SELECT name FROM pipelines WHERE account_id = $1 AND external_id = $2`,
		conta, funilExternoID).Scan(&nome); err != nil {
		return fmt.Errorf("funil externo %d não encontrado nesta conta: %w", funilExternoID, err)
	}

	fmt.Printf("\n== Definir funil principal da conta %s — %s ==\n", conta, modo)
	fmt.Printf("  funil %q (external_id=%d) vai virar o padrão\n", nome, funilExternoID)

	if !gravar {
		fmt.Println("\nFoi dry-run. Rode com -gravar para aplicar de verdade.")
		return nil
	}

	dados, err := credenciais.Kommo(ctx, conta)
	if err != nil {
		return fmt.Errorf("credencial do Kommo: %w", err)
	}
	kc := fabrica(dados.Subdominio, dados.Token, conta.String())

	if err := kc.DefinirFunilPrincipal(ctx, funilExternoID); err != nil {
		return err
	}
	fmt.Printf("  [OK] %q agora é o funil principal da conta\n", nome)
	return nil
}

// kommoLead pergunta ao Kommo onde um lead está DE VERDADE agora (funil/etapa),
// para comparar com o que temos localmente. É o que confirma se o card do lead
// saiu do pipeline que nossos registros dizem — a causa do 400 NotSupportedChoice
// ao tentar mover para um status de outro pipeline.
func kommoLead(ctx context.Context, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, conta uuid.UUID, leadID int64) error {
	dados, err := credenciais.Kommo(ctx, conta)
	if err != nil {
		return fmt.Errorf("sem credencial do Kommo: %w", err)
	}
	kc := fabrica(dados.Subdominio, dados.Token, conta.String())
	l, err := kc.LeadPorID(ctx, leadID)
	if err != nil {
		return fmt.Errorf("LeadPorID(%d): %w", leadID, err)
	}
	fmt.Printf("\n== Lead %d no Kommo (conta %s) ==\n", leadID, conta)
	fmt.Printf("  nome=%q\n  funil ATUAL no Kommo = %q\n  etapa ATUAL no Kommo = %q\n  atualizado=%s\n",
		l.Nome, l.Funil, l.Etapa, l.Atualizado.Format("02/01/2006 15:04"))
	return nil
}

// diagnosticarPipelines dumpa os pipelines (com external_id) e suas etapas, para
// as contas com reavaliação. É o que revela se a etapa "agendamento" liberada e a
// etapa de entrada da Revalidar estão no MESMO pipeline — se não estiverem, mover
// para lá dá 400 NotSupportedChoice no Kommo (cross-pipeline).
func diagnosticarPipelines(ctx context.Context, db *pgxpool.Pool, filtro uuid.UUID) error {
	fmt.Printf("\n== Pipelines + etapas (external_id) das contas com reavaliação ==\n")
	arg := "%reavaliar%"
	q := `SELECT DISTINCT a.id, a.name FROM accounts a
	      JOIN automation_rules r ON r.account_id = a.id AND r.actions::text LIKE $1`
	args := []any{arg}
	if filtro != uuid.Nil {
		q += ` WHERE a.id = $2`
		args = append(args, filtro)
	}
	q += ` ORDER BY a.name`
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type c struct {
		id   uuid.UUID
		nome string
	}
	var contas []c
	for rows.Next() {
		var x c
		if err := rows.Scan(&x.id, &x.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, x)
	}
	rows.Close()

	for _, conta := range contas {
		fmt.Printf("\n─────── %s ───────\n", conta.nome)
		prows, err := db.Query(ctx,
			`SELECT p.name, p.external_id, p.sort, s.name, s.external_id, s.sort
			 FROM pipeline_stages s JOIN pipelines p ON p.id = s.pipeline_id
			 WHERE s.account_id = $1 ORDER BY p.sort, s.sort`, conta.id)
		if err != nil {
			return err
		}
		ultimoFunil := ""
		for prows.Next() {
			var funil, etapa string
			var funilExt, etapaExt *int64
			var funilSort, etapaSort int32
			if err := prows.Scan(&funil, &funilExt, &funilSort, &etapa, &etapaExt, &etapaSort); err != nil {
				prows.Close()
				return err
			}
			if funil != ultimoFunil {
				fmt.Printf("  PIPELINE %q (ext=%v, sort=%d)\n", funil, deref64(funilExt), funilSort)
				ultimoFunil = funil
			}
			marca := ""
			if strings.Contains(strings.ToLower(etapa), "agenda") {
				marca = "  ← agendamento"
			}
			fmt.Printf("    sort=%-5d %-32q ext=%v%s\n", etapaSort, etapa, deref64(etapaExt), marca)
		}
		prows.Close()
	}
	return nil
}

// notaPadraoMov é o critério de movimentação usado quando a conta não tem o
// bloco <MOVIMENTACAO_DE_CARD> no prompt (ex.: só nomeia a etapa). Resume a regra
// comum dos playbooks: só move com agendamento concreto, nunca com dado solto.
const notaPadraoMov = "O lead confirmou um agendamento CONCRETO — dia + horário/período para levar o equipamento à loja, OU pediu coleta/delivery informando endereço e dia. Exige data real (\"quinta\", \"amanhã de manhã\"); nunca com \"talvez\", \"vou ver\" ou \"depois\". NÃO mova por só coletar dados (equipamento, problema, nome), tirar dúvida, pergunta de preço, garantia de fábrica, cliente da base ou fora do escopo."

// etapaAlvoDoPrompt extrai do playbook o nome da etapa que a IA deve usar para
// mover o card — a conta escreve isso em `Mova o card do lead para a etapa "X"`.
func etapaAlvoDoPrompt(prompt string) string {
	m := regexp.MustCompile(`para a etapa "([^"]+)"`).FindStringSubmatch(prompt)
	if len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// notaDeMovimentacao usa o próprio bloco <MOVIMENTACAO_DE_CARD> da conta como
// critério (o que a reavaliação lê em "mova quando: …"), tirando a instrução de
// execução da tool ({{NOME_DA_TOOL}}). Sem bloco, cai na nota padrão.
func notaDeMovimentacao(prompt string) string {
	ini := strings.Index(prompt, "<MOVIMENTACAO_DE_CARD>")
	fim := strings.Index(prompt, "</MOVIMENTACAO_DE_CARD>")
	if ini >= 0 && fim > ini {
		bloco := prompt[ini+len("<MOVIMENTACAO_DE_CARD>") : fim]
		if k := strings.Index(bloco, "Quando as condições"); k >= 0 {
			bloco = bloco[:k]
		}
		if k := strings.Index(bloco, "{{"); k >= 0 {
			bloco = bloco[:k]
		}
		bloco = strings.Join(strings.Fields(bloco), " ")
		if len(bloco) > 900 {
			bloco = strings.TrimSpace(bloco[:900])
		}
		if strings.TrimSpace(bloco) != "" {
			return bloco
		}
	}
	return notaPadraoMov
}

// liberarAgendado preenche o allowed_stages do tool mover_card de cada conta com
// a etapa de agendamento que o PRÓPRIO playbook manda usar, e a nota com o
// critério do bloco <MOVIMENTACAO_DE_CARD>. Assim a Revalidar (e o agente na
// conversa) passam a mover o card — mas só para essa etapa e só sob a regra
// escrita pela conta. Também liga o tool (enabled=true) para o agente mover em
// tempo real. Dry-run mostra o plano; -gravar aplica. Conta sem regra de
// movimentação (ex.: AssisTech) fica de fora — nada a liberar.
func liberarAgendado(ctx context.Context, db *pgxpool.Pool, filtro uuid.UUID, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO a liberação"
	}
	fmt.Printf("\n== Liberar etapa de agendamento para a Revalidar mover — %s ==\n", modo)

	arg := "%reavaliar%"
	q := `SELECT DISTINCT a.id, a.name FROM accounts a
	      JOIN automation_rules r ON r.account_id = a.id AND r.actions::text LIKE $1`
	args := []any{arg}
	if filtro != uuid.Nil {
		q += ` WHERE a.id = $2`
		args = append(args, filtro)
	}
	q += ` ORDER BY a.name`
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()

	feitas, puladas := 0, 0
	for _, c := range contas {
		var prompt string
		var tools []byte
		if err := db.QueryRow(ctx,
			`SELECT system_prompt, tools FROM ai_agents WHERE account_id = $1 LIMIT 1`, c.id).
			Scan(&prompt, &tools); err != nil {
			fmt.Printf("  [%s] sem agente — pulada\n", c.nome)
			puladas++
			continue
		}

		alvo := etapaAlvoDoPrompt(prompt)
		if alvo == "" {
			fmt.Printf("  [%s] playbook não nomeia etapa de movimentação — pulada (nada a liberar)\n", c.nome)
			puladas++
			continue
		}

		// Resolve a etapa pelo nome, primeiro no funil de entrada (o mesmo que a
		// Revalidar condiciona), depois em qualquer funil.
		var pipeEntrada uuid.UUID
		_ = db.QueryRow(ctx,
			`SELECT s.pipeline_id FROM pipeline_stages s JOIN pipelines p ON p.id = s.pipeline_id
			 WHERE s.account_id = $1 ORDER BY p.sort, s.sort LIMIT 1`, c.id).Scan(&pipeEntrada)

		var etapaID uuid.UUID
		var etapaNome string
		err := db.QueryRow(ctx,
			`SELECT s.id, s.name FROM pipeline_stages s
			 WHERE s.account_id = $1 AND s.pipeline_id = $2 AND lower(btrim(s.name)) = lower(btrim($3))
			 ORDER BY s.sort LIMIT 1`, c.id, pipeEntrada, alvo).Scan(&etapaID, &etapaNome)
		if err != nil {
			err = db.QueryRow(ctx,
				`SELECT s.id, s.name FROM pipeline_stages s JOIN pipelines p ON p.id = s.pipeline_id
				 WHERE s.account_id = $1 AND lower(btrim(s.name)) = lower(btrim($2))
				 ORDER BY p.sort, s.sort LIMIT 1`, c.id, alvo).Scan(&etapaID, &etapaNome)
		}
		if err != nil {
			fmt.Printf("  [%s] etapa %q do playbook NÃO existe no funil — pulada (revise o nome)\n", c.nome, alvo)
			puladas++
			continue
		}

		nota := notaDeMovimentacao(prompt)
		antesEnabled, novoTools, err := patchMoverCard(tools, etapaID, nota)
		if err != nil {
			fmt.Printf("  [%s] tools ilegível: %v — pulada\n", c.nome, err)
			puladas++
			continue
		}

		fmt.Printf("\n  [%s]\n    etapa liberada: %q  id=%s\n    mover_card.enabled: %v → true\n    nota (critério): %s\n",
			c.nome, etapaNome, etapaID, antesEnabled, corta(nota, 220))

		if gravar {
			if _, err := db.Exec(ctx, `UPDATE ai_agents SET tools = $1 WHERE account_id = $2`, novoTools, c.id); err != nil {
				fmt.Printf("    FALHA ao gravar: %v\n", err)
				continue
			}
			fmt.Printf("    [LIBERADA]\n")
		}
		feitas++
	}

	fmt.Printf("\n== %d liberada(s), %d pulada(s) — %s ==\n", feitas, puladas, modo)
	if !gravar {
		fmt.Println("Foi dry-run. Confira as etapas e notas e rode com -liberar-agendado -gravar.")
	}
	return nil
}

// preencherEtapas fecha o passivo: as conversas que a ingestão da v2 criou sem
// funil/etapa e que, por isso, nenhuma regra com condição de etapa enxerga. Lê o
// card no CRM e grava os nomes no espelho — não escreve nada no Kommo.
func preencherEtapas(ctx context.Context, db *pgxpool.Pool, motor *handlers.Servidor, teto int, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO"
	}
	fmt.Printf("\n== Preencher funil/etapa das conversas (passivo da v2) — %s ==\n\n", modo)

	contas, nomes, err := handlers.ContasComReavaliacao(ctx, db)
	if err != nil {
		return err
	}
	totalSem, totalOK, totalNao := 0, 0, 0
	for _, conta := range contas {
		ids, leads, err := handlers.ConversasSemEtapa(ctx, db, conta, teto)
		if err != nil {
			fmt.Printf("  [%s] falha ao listar: %v\n", nomes[conta], err)
			continue
		}
		totalSem += len(ids)
		fmt.Printf("  [%s] %d conversa(s) sem etapa\n", nomes[conta], len(ids))
		for i := range ids {
			funil, etapa, ok := motor.PreencherEtapaDaConversa(ctx, conta, ids[i], leads[i], gravar)
			if !ok {
				totalNao++
				continue
			}
			totalOK++
			if totalOK <= 5 || !gravar {
				fmt.Printf("      card %d → [%s] %q\n", leads[i], funil, etapa)
			}
		}
	}
	fmt.Printf("\n== %d sem etapa; %d resolvidas, %d sem resposta do CRM ==\n", totalSem, totalOK, totalNao)
	if !gravar {
		fmt.Println("Foi dry-run. Rode com -preencher-etapas -gravar para aplicar.")
	}
	return nil
}

// reavaliarEmLote roda a reavaliação de ficha nas contas com a automação ATIVA,
// agora, sem esperar o gatilho periódico — que hoje nunca casa porque a conversa
// nasce sem funil/etapa. Dry-run mostra o alcance; -gravar executa de verdade
// (escreve na ficha do lead no CRM).
func reavaliarEmLote(ctx context.Context, db *pgxpool.Pool, motor *handlers.Servidor,
	janela time.Duration, teto int, comEtapa, gravar bool,
) error {
	modo := "DRY-RUN (não escreve no CRM)"
	if gravar {
		modo = "EXECUTANDO de verdade"
	}
	movimento := "só ficha (NÃO move card)"
	if comEtapa {
		movimento = "ficha + MOVIMENTO de card"
	}
	fmt.Printf("\n== Reavaliação de ficha agora — %s ==\n", modo)
	fmt.Printf("   escopo: automação ativa | janela %s | teto %d por conta | %s\n\n", janela, teto, movimento)

	contas, nomes, err := handlers.ContasComReavaliacao(ctx, db)
	if err != nil {
		return err
	}
	if len(contas) == 0 {
		fmt.Println("nenhuma conta com automação de reavaliação ativa")
		return nil
	}

	totalAlvos, totalOK, totalFalha := 0, 0, 0
	for _, conta := range contas {
		alvos, err := handlers.AlvosDaReavaliacao(ctx, db, conta, nomes[conta], janela, teto)
		if err != nil {
			fmt.Printf("  [%s] falha ao listar alvos: %v\n", nomes[conta], err)
			continue
		}
		totalAlvos += len(alvos)
		fmt.Printf("  [%s] %d conversa(s)\n", nomes[conta], len(alvos))
		if !gravar {
			continue
		}
		ok, falha := 0, 0
		for _, a := range alvos {
			relato, sucesso := motor.ReavaliarConversa(ctx, a.ContaID, a.ConversaID, comEtapa)
			if sucesso {
				ok++
				fmt.Printf("      %-24s %s\n", corta(a.Lead, 24), relato)
			} else {
				falha++
				fmt.Printf("      %-24s FALHOU: %s\n", corta(a.Lead, 24), relato)
			}
		}
		totalOK += ok
		totalFalha += falha
		fmt.Printf("    → ok=%d falha=%d\n", ok, falha)
	}

	fmt.Printf("\n== %d conta(s), %d conversa(s) no alcance", len(contas), totalAlvos)
	if gravar {
		fmt.Printf(" — %d reavaliadas, %d falharam", totalOK, totalFalha)
	}
	fmt.Println(" ==")
	if !gravar {
		fmt.Println("Foi dry-run. Rode com -reavaliar-agora -gravar para executar.")
	}
	return nil
}

// diagnosticarResumos mostra quem está criando resumo e quando. A v2 grava
// via='manual' e registra "uso de IA" no log; resumo que aparece sem esse rastro
// veio de FORA — o v1 continua vivo no mesmo banco.
func diagnosticarResumos(ctx context.Context, db *pgxpool.Pool, horas int) error {
	fmt.Printf("\n== Resumos criados nas últimas %dh ==\n\n", horas)
	rows, err := db.Query(ctx, `
		SELECT a.name, s.created_at, coalesce(s.via,''), coalesce(s.data_collected,''), s.lead_label
		FROM summaries s JOIN accounts a ON a.id = s.account_id
		WHERE s.created_at > now() - ($1::text || ' hours')::interval
		ORDER BY s.created_at DESC
		LIMIT 40`, strconv.Itoa(horas))
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	porVia := map[string]int{}
	for rows.Next() {
		var conta, via, coletado, lead string
		var quando pgtype.Timestamptz
		if err := rows.Scan(&conta, &quando, &via, &coletado, &lead); err != nil {
			return err
		}
		n++
		porVia[via]++
		if n <= 20 {
			fmt.Printf("  [%s] %s  via=%-8s %s\n", conta, quandoTS(quando), via, corta(lead, 24))
		}
	}
	fmt.Printf("\n  total: %d\n  por via:\n", n)
	for k, v := range porVia {
		fmt.Printf("    %-24s %d\n", k, v)
	}

	fmt.Println("\n== Contagem por hora (UTC) ==")
	hrows, err := db.Query(ctx, `
		SELECT date_trunc('hour', created_at) AS h, count(*)
		FROM summaries WHERE created_at > now() - ($1::text || ' hours')::interval
		GROUP BY 1 ORDER BY 1 DESC LIMIT 24`, strconv.Itoa(horas))
	if err != nil {
		return err
	}
	defer hrows.Close()
	for hrows.Next() {
		var h pgtype.Timestamptz
		var c int64
		if err := hrows.Scan(&h, &c); err != nil {
			return err
		}
		fmt.Printf("  %s  %d\n", quandoTS(h), c)
	}
	return nil
}

// reregistrarWebhookZap reaponta o webhook de cada conta para esta API.
//
// Existe porque o conserto do sufixo na URL só vale para registros NOVOS: a
// instância que já estava com addUrlTypesMessages ligado continua postando em
// .../messages/text — e cada mensagem do lead vira um 404 silencioso — até
// alguém registrar de novo. Fazer isso pelo painel exigiria login; aqui roda
// dentro da VPC com as credenciais que a própria aplicação usa.
func reregistrarWebhookZap(ctx context.Context, db *pgxpool.Pool, creds *credencial.Servico,
	publicURL string, log *slog.Logger, gravar bool,
) error {
	if strings.TrimSpace(publicURL) == "" {
		return fmt.Errorf("PUBLIC_API_URL vazia: sem ela o registro apontaria o provedor para lugar nenhum")
	}
	fmt.Printf("\n== Webhook do WhatsApp — %s ==\n", modoTexto(gravar))

	rows, err := db.Query(ctx, `SELECT id, name FROM accounts ORDER BY name`)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	provider := uazapi.New(log)
	base := strings.TrimRight(publicURL, "/")
	ok, semZap, falhas := 0, 0, 0
	for _, c := range contas {
		dados, err := creds.Uazapi(ctx, c.id)
		if err != nil || dados.InstanceToken == "" {
			fmt.Printf("  [%s] sem WhatsApp configurado — nada a fazer\n", c.nome)
			semZap++
			continue
		}
		url := base + "/webhooks/whatsapp/" + c.id.String()
		fmt.Printf("  [%s] %s\n", c.nome, url)

		cr := conversation.Credenciais{
			ContaID: c.id.String(), URLServidor: dados.URL,
			AdminToken: dados.AdminToken, InstanceToken: dados.InstanceToken,
		}

		// O que a instância tem HOJE, antes de qualquer decisão. Um dry-run que
		// só mostra o que escreveria não serve para diagnosticar: a pergunta que
		// aparece na investigação é sempre "o que está lá agora?".
		//
		// O filtro que importa é o `wasSentByApi`. Sem ele, cada mensagem que a
		// nossa própria API envia volta pelo webhook como `fromMe`, e a ingestão
		// trata isso como intervenção humana — a conversa é assumida e a IA cala
		// para sempre. Uma instância pode ter VÁRIOS webhooks; basta um sem o
		// filtro para o eco entrar.
		estados, err := provider.ConsultarWebhook(ctx, cr)
		if err != nil {
			fmt.Printf("      não consegui ler o que está registrado: %v\n", err)
		}
		for _, e := range estados {
			marca := "ok"
			if !contemFiltro(e.ExcluiMensagens, "wasSentByApi") {
				marca = "SEM wasSentByApi — o eco da nossa API entra por aqui"
			}
			if !e.Ativo {
				marca = "desativado"
			}
			fmt.Printf("      · %s\n        filtros=%v eventos=%v ativo=%v tipoNaURL=%v → %s\n",
				e.URL, e.ExcluiMensagens, e.Eventos, e.Ativo, e.TipoNaURL, marca)
		}
		if len(estados) == 0 && err == nil {
			fmt.Printf("      · nenhum webhook registrado na instância\n")
		}

		if !gravar {
			continue
		}
		if err := provider.RegistrarWebhook(ctx, cr, url, ""); err != nil {
			fmt.Printf("      FALHOU: %v\n", err)
			falhas++
			continue
		}
		ok++
	}
	fmt.Printf("\n  %d registrada(s) · %d sem WhatsApp · %d falha(s)\n", ok, semZap, falhas)
	if !gravar {
		fmt.Println("  Foi dry-run. Rode com -webhook-zap -gravar para registrar.")
	}
	return nil
}

func modoTexto(gravar bool) string {
	if gravar {
		return "REGISTRANDO"
	}
	return "dry-run"
}

// contasSemAgente acha as contas sem linha em ai_agents.
//
// Na v1 essa linha vinha pronta de fora; numa instalação nova a conta nascia
// sem ela e a tela do agente respondia 500 — e salvar também não resolvia,
// porque toda escrita do agente é UPDATE. O código já garante a linha na
// criação da conta e na primeira leitura; isto aqui é para enxergar o passivo
// e limpá-lo de uma vez, sem depender de alguém abrir cada tela.
func contasSemAgente(ctx context.Context, db *pgxpool.Pool, gravar bool) error {
	fmt.Printf("\n== Contas sem configuração de agente ==\n")
	rows, err := db.Query(ctx, `
		SELECT a.id, a.name
		FROM accounts a
		LEFT JOIN ai_agents ia ON ia.account_id = a.id
		WHERE ia.account_id IS NULL
		ORDER BY a.name`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type conta struct {
		id   uuid.UUID
		nome string
	}
	var faltando []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			return err
		}
		faltando = append(faltando, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if len(faltando) == 0 {
		fmt.Println("  nenhuma — toda conta tem a linha do agente.")
		return nil
	}
	for _, c := range faltando {
		fmt.Printf("  [%s] %s\n", c.nome, c.id)
	}
	if !gravar {
		fmt.Printf("\n  %d conta(s). Foi dry-run: rode com -sem-agente -gravar para criar.\n", len(faltando))
		return nil
	}

	criadas := 0
	for _, c := range faltando {
		// Só account_id: o resto são os padrões que o próprio schema declara
		// (gpt-4o-mini, 0.7, 08:00–19:00, America/Sao_Paulo). Idempotente pela
		// unicidade de account_id — rodar de novo não duplica.
		if _, err := db.Exec(ctx, `
			INSERT INTO ai_agents (account_id) VALUES ($1)
			ON CONFLICT (account_id) DO NOTHING`, c.id); err != nil {
			fmt.Printf("  FALHOU %s: %v\n", c.nome, err)
			continue
		}
		criadas++
	}
	fmt.Printf("\n  %d de %d conta(s) ganharam a linha do agente.\n", criadas, len(faltando))
	return nil
}

// diagnosticarRuns responde "que leads a automação executou, e em quais deu tudo
// certo?". O histórico em automation_runs é a única fonte que sabe disso: o log
// do tick só grita quando FALHA, então sucesso não aparece em lugar nenhum.
//
// Separa em três montes porque são três conversas diferentes com o operador:
// escreveu algo no card, não tinha nada para escrever, e falhou.
func diagnosticarRuns(ctx context.Context, db *pgxpool.Pool, horas int) error {
	fmt.Printf("\n== Execuções da automação nas últimas %dh ==\n", horas)
	rows, err := db.Query(ctx, `
		SELECT a.name, coalesce(r.name,'(regra removida)'), x.created_at,
		       x.lead_label, x.result, x.ok
		FROM automation_runs x
		JOIN accounts a ON a.id = x.account_id
		LEFT JOIN automation_rules r ON r.id = x.rule_id
		WHERE x.created_at > now() - ($1::text || ' hours')::interval
		ORDER BY x.created_at DESC
		LIMIT 4000`, strconv.Itoa(horas))
	if err != nil {
		return err
	}
	defer rows.Close()

	type exec struct {
		conta, regra, lead, resultado string
		quando                        pgtype.Timestamptz
	}
	var preencheu, semNada, falhou []exec
	porConta := map[string]int{}
	total := 0
	for rows.Next() {
		var e exec
		var ok bool
		if err := rows.Scan(&e.conta, &e.regra, &e.quando, &e.lead, &e.resultado, &ok); err != nil {
			return err
		}
		total++
		porConta[e.conta]++
		switch {
		case !ok:
			falhou = append(falhou, e)
		case escreveuAlgo(e.resultado):
			preencheu = append(preencheu, e)
		default:
			semNada = append(semNada, e)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	fmt.Printf("   %d execução(ões) · %d preencheram campo · %d sem nada a preencher · %d falharam\n",
		total, len(preencheu), len(semNada), len(falhou))

	// A pergunta é "QUAIS LEADS foram bem", não "quantas passadas foram bem": o
	// mesmo card aparece de hora em hora, e listar execução por execução conta o
	// mesmo lead cinco vezes. Agrupa por card.
	type porLead struct {
		conta, lead string
		card        int64
		passadas    int
		campos      int
		ultima      pgtype.Timestamptz
	}
	agrupado := map[string]*porLead{}
	var ordem []string
	for _, e := range preencheu {
		card := cardDoResultado(e.resultado)
		chave := fmt.Sprintf("%s|%d|%s", e.conta, card, e.lead)
		g, ok := agrupado[chave]
		if !ok {
			g = &porLead{conta: e.conta, lead: e.lead, card: card, ultima: e.quando}
			agrupado[chave] = g
			ordem = append(ordem, chave)
		}
		g.passadas++
		g.campos += camposDoResultado(e.resultado)
	}
	fmt.Printf("\n--- LEADS COM TUDO OK (%d lead(s) distinto(s), %d escrita(s)) ---\n",
		len(ordem), len(preencheu))
	if len(ordem) == 0 {
		fmt.Println("  (nenhum)")
	}
	for _, k := range ordem {
		g := agrupado[k]
		fmt.Printf("  [%-22s] card %-10d %-26s %2d campo(s) em %d passada(s)  última %s\n",
			corta(g.conta, 22), g.card, corta(g.lead, 26), g.campos, g.passadas, quandoTS(g.ultima))
	}

	fmt.Printf("\n--- OK, MAS NADA A PREENCHER (%d) ---\n", len(semNada))
	if len(semNada) == 0 {
		fmt.Println("  (nenhuma)")
	}
	for i, e := range semNada {
		if i >= 25 {
			fmt.Printf("  … e mais %d\n", len(semNada)-25)
			break
		}
		fmt.Printf("  [%s] %s  %-26s %s\n", e.conta, quandoTS(e.quando), corta(e.lead, 26), umaLinha(e.resultado))
	}

	fmt.Printf("\n--- FALHARAM (%d) ---\n", len(falhou))
	if len(falhou) == 0 {
		fmt.Println("  (nenhuma)")
	}
	// Falha vai INTEIRA para a tela: é o texto do erro que diz se foi timeout,
	// conexão recusada ou recusa da API, e cortar em 110 caracteres esconde
	// exatamente a parte que importa.
	for i, e := range falhou {
		if i >= 40 {
			fmt.Printf("  … e mais %d\n", len(falhou)-40)
			break
		}
		fmt.Printf("  [%s] %s  %s\n      %s\n", e.conta, quandoTS(e.quando), corta(e.lead, 26),
			strings.Join(strings.Fields(strings.ReplaceAll(e.resultado, "\n", " ")), " "))
	}

	fmt.Println("\n--- por conta ---")
	contas := make([]string, 0, len(porConta))
	for c := range porConta {
		contas = append(contas, c)
	}
	sort.Strings(contas)
	for _, c := range contas {
		fmt.Printf("  %-24s %d\n", c, porConta[c])
	}
	return nil
}

// cardNoResultado pesca o id do card na frase do resultado. É a única ligação
// entre a execução e o lead no CRM — automation_runs guarda o rótulo, não o id.
var cardNoResultado = regexp.MustCompile(`no card (\d+)`)

func cardDoResultado(resultado string) int64 {
	m := cardNoResultado.FindStringSubmatch(resultado)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n
}

func camposDoResultado(resultado string) int {
	m := camposEscritos.FindStringSubmatch(strings.TrimSpace(resultado))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// camposEscritos é o número que abre o resultado da reavaliação:
// "3 campo(s) reextraído(s) no card 26489015 (2 já preenchido(s), mantido(s))".
// Casar por substring aqui daria errado — "10 campo(s)" contém "0 campo".
var camposEscritos = regexp.MustCompile(`^(\d+) campo`)

// escreveuAlgo separa "rodou e mudou o card" de "rodou e não tinha o que mudar".
// São dois sucessos diferentes, e confundi-los é o que faz um relatório dizer
// que 157 leads foram preenchidos quando 150 deles não tinham nada a preencher.
func escreveuAlgo(resultado string) bool {
	m := camposEscritos.FindStringSubmatch(strings.TrimSpace(resultado))
	if m == nil {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err == nil && n > 0
}

// umaLinha achata o resultado para caber numa linha de terminal — ele vem com
// quebras quando lista vários campos.
func umaLinha(s string) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
	return corta(s, 110)
}

func quandoTS(t pgtype.Timestamptz) string {
	if !t.Valid {
		return "—"
	}
	return t.Time.UTC().Format("02/01 15:04")
}

// diagnosticarCard responde "por que a IA não mexeu NESTE card?": acha a conversa
// pelo id do lead no Kommo e confere, um a um, os portões que a reavaliação
// diária precisa atravessar — conversa existe, IA no volante, e sobretudo a
// CONDIÇÃO DE ETAPA da regra, que só casa se o funil/etapa locais estiverem
// preenchidos.
func diagnosticarCard(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID, leadID int64) {
	fmt.Printf("\n== Card %d na conta %s ==\n\n", leadID, conta)

	var convID uuid.UUID
	var nome, tel, funil, etapa, status string
	var paused, human bool
	var ultima, criada pgtype.Timestamptz
	err := db.QueryRow(ctx,
		`SELECT id, name, phone, funnel, stage, status, paused, human, last_message_at, created_at
		 FROM conversations WHERE account_id = $1 AND external_lead_id = $2
		 ORDER BY created_at LIMIT 1`, conta, leadID).
		Scan(&convID, &nome, &tel, &funil, &etapa, &status, &paused, &human, &ultima, &criada)
	if err != nil {
		fmt.Printf("PORTÃO 1 — conversa vinculada a este card: NÃO existe (%v)\n", err)
		fmt.Println("  Sem conversa, não há o que reavaliar: a reavaliação varre CONVERSAS, não cards.")
		return
	}
	fmt.Printf("PORTÃO 1 — conversa: OK  %s  %q  tel=%s\n", convID, nome, tel)
	fmt.Printf("  criada=%s  última mensagem=%s\n", quando(criada), quando(ultima))

	// Desde 11/08 este portão NÃO barra mais a ficha: ela vale para conversa
	// atendida por humano também — foi o ajuste pedido. O que continua barrado é
	// o MOVIMENTO do card, porque mover dispara salesbot e pode ressuscitar card
	// que o atendente já fechou.
	fmt.Printf("\nPORTÃO 2 — quem está no volante: ")
	if human || paused {
		fmt.Printf("HUMANO (human=%v paused=%v status=%q)\n", human, paused, status)
		fmt.Println("  A FICHA é preenchida assim mesmo (o que o humano digitou não é sobrescrito).")
		fmt.Println("  O turno do agente e o MOVIMENTO de etapa é que não rodam nesta conversa.")
	} else {
		fmt.Printf("IA (human=false paused=false status=%q)\n", status)
	}

	fmt.Printf("\nPORTÃO 3 — condição de etapa da regra Revalidar:\n")
	fmt.Printf("  funil local  = %q\n  etapa local  = %q\n", funil, etapa)
	if strings.TrimSpace(funil) == "" || strings.TrimSpace(etapa) == "" {
		fmt.Println("  BLOQUEADO: funil/etapa VAZIOS na conversa.")
		fmt.Println("  A regra é periódica e o evento periódico não traz etapa; o motor resolve a")
		fmt.Println("  etapa pelo NOME gravado na conversa. Vazio => a condição nunca casa => a")
		fmt.Println("  reavaliação não roda para este lead.")
	} else {
		var etapaID uuid.UUID
		e := db.QueryRow(ctx,
			`SELECT s.id FROM pipeline_stages s JOIN pipelines p ON p.id = s.pipeline_id
			 WHERE s.account_id = $1 AND p.name = $2 AND s.name = $3`, conta, funil, etapa).Scan(&etapaID)
		if e != nil {
			fmt.Printf("  BLOQUEADO: %q/%q não casa com nenhuma etapa sincronizada (%v)\n", funil, etapa, e)
		} else {
			fmt.Printf("  etapa resolvida = %s\n", etapaID)
			var cond string
			if e := db.QueryRow(ctx,
				`SELECT conditions::text FROM automation_rules
				 WHERE account_id = $1 AND actions::text LIKE '%reavaliar%' AND active
				 ORDER BY created_at LIMIT 1`, conta).Scan(&cond); e != nil {
				fmt.Printf("  regra Revalidar ATIVA: nenhuma (%v)\n", e)
			} else if strings.Contains(cond, etapaID.String()) {
				fmt.Println("  OK: a etapa do card é exatamente a que a regra exige.")
			} else {
				fmt.Printf("  BLOQUEADO: a regra exige outra etapa.\n  condição = %s\n", cond)
			}
		}
	}

	var n int64
	_ = db.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id = $1`, convID).Scan(&n)
	fmt.Printf("\nPORTÃO 4 — mensagens para extrair: %d\n", n)
}

// diagnosticarContasDasConversas diz a que conta pertence cada conversa de uma
// lista (ids separados por vírgula) e se a conta tem credencial da OpenAI — é o
// que transforma "a IA não responde nestas conversas" em "estas contas estão sem
// IA, e por quê".
func diagnosticarContasDasConversas(ctx context.Context, db *pgxpool.Pool, csv string) error {
	var ids []uuid.UUID
	for _, s := range strings.Split(csv, ",") {
		if id, err := uuid.Parse(strings.TrimSpace(s)); err == nil {
			ids = append(ids, id)
		}
	}
	fmt.Printf("\n== Contas de %d conversa(s) ==\n\n", len(ids))

	rows, err := db.Query(ctx, `
		SELECT a.name, count(*),
		       bool_or(cr.account_id IS NOT NULL) AS tem_openai
		FROM conversations c
		JOIN accounts a ON a.id = c.account_id
		LEFT JOIN credentials cr ON cr.account_id = a.id AND cr.kind = 'openai'
		WHERE c.id = ANY($1)
		GROUP BY a.name ORDER BY count(*) DESC`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var nome string
		var n int64
		var temChave bool
		if err := rows.Scan(&nome, &n, &temChave); err != nil {
			return err
		}
		chave := "SEM chave OpenAI própria (usa a da plataforma)"
		if temChave {
			chave = "tem chave OpenAI própria"
		}
		fmt.Printf("  %-28s %3d conversa(s)   %s\n", nome, n, chave)
	}

	fmt.Println("\n-- credencial openai por conta (todas as contas) --")
	crows, err := db.Query(ctx, `
		SELECT a.name, (cr.account_id IS NOT NULL) AS tem
		FROM accounts a LEFT JOIN credentials cr ON cr.account_id = a.id AND cr.kind = 'openai'
		ORDER BY a.name`)
	if err != nil {
		return err
	}
	defer crows.Close()
	com, sem := 0, 0
	for crows.Next() {
		var nome string
		var tem bool
		if err := crows.Scan(&nome, &tem); err != nil {
			return err
		}
		if tem {
			com++
		} else {
			sem++
			fmt.Printf("    %-28s SEM chave própria\n", nome)
		}
	}
	fmt.Printf("  (%d conta(s) com chave própria, %d sem)\n", com, sem)
	return nil
}

// diagnosticarCamposIA lista os campos que a IA preenche em cada conta. Interessa
// porque preencher certos campos (uma data de agendamento, por exemplo) pode
// disparar salesbot do lado do Kommo — a mensagem automática que o cliente não
// quer. Com -desligar-campo <texto> tira o ai_fill dos campos cujo nome casa.
func diagnosticarCamposIA(ctx context.Context, db *pgxpool.Pool, filtro uuid.UUID, desligar string, gravar bool) error {
	fmt.Printf("\n== Campos que a IA preenche ==\n")
	if desligar != "" {
		modo := "DRY-RUN"
		if gravar {
			modo = "GRAVANDO"
		}
		fmt.Printf("(desligando ai_fill dos campos que casam com %q — %s)\n", desligar, modo)
	}

	q := `SELECT a.name, c.account_id, c.id, c.name, c.field_type, c.ai_fill_enabled, c.ai_fill_instruction
	      FROM custom_fields c JOIN accounts a ON a.id = c.account_id
	      WHERE c.entity = 'lead' AND c.ai_fill_enabled = true`
	args := []any{}
	if filtro != uuid.Nil {
		q += ` AND c.account_id = $1`
		args = append(args, filtro)
	}
	q += ` ORDER BY a.name, c.sort, c.name`
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type campo struct {
		conta, nome, tipo, instr string
		contaID, id              uuid.UUID
	}
	var campos []campo
	for rows.Next() {
		var c campo
		var lig bool
		if err := rows.Scan(&c.conta, &c.contaID, &c.id, &c.nome, &c.tipo, &lig, &c.instr); err != nil {
			rows.Close()
			return err
		}
		campos = append(campos, c)
	}
	rows.Close()

	ultima, desligados := "", 0
	for _, c := range campos {
		if c.conta != ultima {
			fmt.Printf("\n  ── %s ──\n", c.conta)
			ultima = c.conta
		}
		alvo := desligar != "" && strings.Contains(strings.ToLower(c.nome), strings.ToLower(desligar))
		marca := ""
		if alvo {
			marca = "   ← DESLIGAR"
		}
		fmt.Printf("    %-34q tipo=%-10s %s%s\n", c.nome, c.tipo, corta(c.instr, 60), marca)
		if alvo && gravar {
			if _, err := db.Exec(ctx, `UPDATE custom_fields SET ai_fill_enabled = false WHERE id = $1 AND account_id = $2`, c.id, c.contaID); err != nil {
				fmt.Printf("      FALHA: %v\n", err)
				continue
			}
			fmt.Printf("      [DESLIGADO] (reverter: UPDATE custom_fields SET ai_fill_enabled=true WHERE id='%s')\n", c.id)
			desligados++
		}
	}
	fmt.Printf("\n== %d campo(s) com IA; %d desligado(s) ==\n", len(campos), desligados)
	return nil
}

// diagnosticarAberturas mostra as conversas criadas numa janela recente e, para
// cada uma, a DIREÇÃO da primeira mensagem e a forma do chat_id. É a evidência de
// quem está "abrindo conversa no CRM": conversa cuja primeira mensagem é NOSSA
// (out) nasceu de um fromMe — o atendente escreveu do celular para um número
// qualquer (fornecedor, contato pessoal) e o pipeline criou card no Kommo. Também
// destaca chat_id que não é conversa de cliente (@newsletter, @broadcast).
func diagnosticarAberturas(ctx context.Context, db *pgxpool.Pool, horas int) error {
	fmt.Printf("\n== Conversas criadas nas últimas %dh (quem abriu card no CRM) ==\n\n", horas)

	rows, err := db.Query(ctx, `
		SELECT a.name, c.id, c.phone, c.chat_id, c.external_lead_id, c.created_at,
		       (SELECT m.direction FROM messages m WHERE m.conversation_id = c.id
		         ORDER BY m.created_at LIMIT 1) AS primeira_dir,
		       (SELECT m.author FROM messages m WHERE m.conversation_id = c.id
		         ORDER BY m.created_at LIMIT 1) AS primeiro_autor,
		       (SELECT count(*) FROM messages m WHERE m.conversation_id = c.id) AS n_msgs
		FROM conversations c JOIN accounts a ON a.id = c.account_id
		WHERE c.created_at > now() - ($1::text || ' hours')::interval
		ORDER BY c.created_at DESC`, strconv.Itoa(horas))
	if err != nil {
		return err
	}
	defer rows.Close()

	type linha struct {
		conta, fone, chat string
		dir, autor        *string
		lead              *int64
		nMsgs             int64
		criada            pgtype.Timestamptz
		id                uuid.UUID
	}
	var todas []linha
	for rows.Next() {
		var l linha
		if err := rows.Scan(&l.conta, &l.id, &l.fone, &l.chat, &l.lead, &l.criada, &l.dir, &l.autor, &l.nMsgs); err != nil {
			return err
		}
		todas = append(todas, l)
	}

	porNos, porLead, semMsg, comCard, estranhos := 0, 0, 0, 0, 0
	for _, l := range todas {
		dir := "—"
		if l.dir != nil {
			dir = *l.dir
		}
		autor := "—"
		if l.autor != nil {
			autor = *l.autor
		}
		card := "SEM card"
		if l.lead != nil {
			card = fmt.Sprintf("card %d", *l.lead)
			comCard++
		}
		marca := ""
		switch {
		case l.dir == nil:
			semMsg++
			marca = "  ⚠ SEM mensagem"
		case dir == "out" || dir == "outbound":
			porNos++
			marca = "  ⚠⚠ ABERTA POR NÓS (fromMe: atendente escreveu primeiro)"
		default:
			porLead++
		}
		if !ehSoDigitos(l.chat) {
			estranhos++
			marca += "  ⚠ chat_id não-numérico"
		}
		fmt.Printf("  [%s] %s  tel=%-16s %s  1ª=%s/%s msgs=%d chat=%s%s\n",
			l.conta, quando(l.criada), l.fone, card, dir, autor, l.nMsgs, corta(l.chat, 40), marca)
	}

	fmt.Printf("\n== %d conversa(s) criadas: %d abertas por NÓS (fromMe), %d pelo lead, %d sem mensagem; %d com card no Kommo; %d chat_id estranho ==\n",
		len(todas), porNos, porLead, semMsg, comCard, estranhos)
	if porNos > 0 {
		fmt.Println("\nAs marcadas com ⚠⚠ são o vazamento: mensagem NOSSA para um número que não era")
		fmt.Println("atendimento (fornecedor, contato pessoal, retorno) criou conversa E card no Kommo.")
	}
	return nil
}

func ehSoDigitos(jid string) bool {
	if i := strings.IndexByte(jid, '@'); i >= 0 {
		jid = jid[:i]
	}
	if jid == "" {
		return false
	}
	for _, r := range jid {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// travarMover DESLIGA o mover_card e ESVAZIA o allowed_stages das contas com
// reavaliação — volta ao estado opt-in (a IA não move até o operador configurar).
// É o freio de emergência do loop "move → salesbot do Kommo confirma → reavalia →
// move de novo" que a liberação destravou. Dry-run mostra o plano; -gravar aplica.
func travarMover(ctx context.Context, db *pgxpool.Pool, filtro uuid.UUID, gravar bool) error {
	modo := "DRY-RUN (não grava)"
	if gravar {
		modo = "GRAVANDO o travamento"
	}
	fmt.Printf("\n== Travar mover_card (opt-in: a IA não move até configurar) — %s ==\n", modo)

	arg := "%reavaliar%"
	q := `SELECT DISTINCT a.id, a.name FROM accounts a
	      JOIN automation_rules r ON r.account_id = a.id AND r.actions::text LIKE $1`
	args := []any{arg}
	if filtro != uuid.Nil {
		q += ` WHERE a.id = $2`
		args = append(args, filtro)
	}
	q += ` ORDER BY a.name`
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()

	feitas := 0
	for _, c := range contas {
		var tools []byte
		if err := db.QueryRow(ctx, `SELECT tools FROM ai_agents WHERE account_id = $1 LIMIT 1`, c.id).Scan(&tools); err != nil {
			fmt.Printf("  [%s] sem agente — pulada\n", c.nome)
			continue
		}
		var arr []map[string]any
		if len(tools) > 0 {
			if err := json.Unmarshal(tools, &arr); err != nil {
				fmt.Printf("  [%s] tools ilegível — pulada\n", c.nome)
				continue
			}
		}
		mexeu := false
		for _, m := range arr {
			if nome, _ := m["name"].(string); nome == "mover_card" {
				m["enabled"] = false
				m["allowed_stages"] = []any{}
				mexeu = true
			}
		}
		fmt.Printf("  [%s] mover_card → enabled=false, allowed_stages=[]  (mexeu=%v)\n", c.nome, mexeu)
		if gravar && mexeu {
			novo, _ := json.Marshal(arr)
			if _, err := db.Exec(ctx, `UPDATE ai_agents SET tools = $1 WHERE account_id = $2`, novo, c.id); err != nil {
				fmt.Printf("    FALHA: %v\n", err)
				continue
			}
			fmt.Printf("    [TRAVADA]\n")
			feitas++
		}
	}
	fmt.Printf("\n== %d conta(s) travada(s) — %s ==\n", feitas, modo)
	return nil
}

// patchMoverCard devolve o tools jsonb com o mover_card ligado e liberado só para
// a etapa dada, preservando os demais tools. Retorna o enabled anterior (para o
// relatório) e o novo jsonb.
func patchMoverCard(tools []byte, etapaID uuid.UUID, nota string) (bool, []byte, error) {
	var arr []map[string]any
	if len(tools) > 0 {
		if err := json.Unmarshal(tools, &arr); err != nil {
			return false, nil, err
		}
	}
	etapa := map[string]any{"stage_id": etapaID.String(), "note": nota}
	antes := false
	achou := false
	for _, m := range arr {
		if nome, _ := m["name"].(string); nome == "mover_card" {
			if b, ok := m["enabled"].(bool); ok {
				antes = b
			}
			m["enabled"] = true
			m["allowed_stages"] = []any{etapa}
			achou = true
		}
	}
	if !achou {
		arr = append(arr, map[string]any{
			"name": "mover_card", "enabled": true, "allowed_stages": []any{etapa},
		})
	}
	novo, err := json.Marshal(arr)
	if err != nil {
		return antes, nil, err
	}
	return antes, novo, nil
}

// diagnosticarAgentes dumpa, por conta que tem regra de reavaliação, o material
// necessário para escrever boas notas de etapa (o critério "mova quando…" que a
// Revalidar lê): o system prompt do agente (o playbook do funil), as etapas com
// sort e id, e o allowed_stages atual do tool mover_card. Não grava — é o que eu
// leio antes de liberar as etapas.
func diagnosticarAgentes(ctx context.Context, db *pgxpool.Pool, filtro uuid.UUID) error {
	fmt.Printf("\n== Agentes + etapas + liberação atual (para escrever as notas) ==\n")
	arg := "%reavaliar%"
	q := `SELECT DISTINCT a.id, a.name FROM accounts a
	      JOIN automation_rules r ON r.account_id = a.id AND r.actions::text LIKE $1`
	args := []any{arg}
	if filtro != uuid.Nil {
		q += ` WHERE a.id = $2`
		args = append(args, filtro)
	}
	q += ` ORDER BY a.name`
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()

	for _, c := range contas {
		fmt.Printf("\n───────────────────────────────────────────\nCONTA %q  id=%s\n", c.nome, c.id)

		// Agente: modelo + system prompt + tool mover_card (allowed_stages).
		var modelo, prompt string
		var tools []byte
		err := db.QueryRow(ctx,
			`SELECT model, system_prompt, tools FROM ai_agents WHERE account_id = $1 LIMIT 1`, c.id).
			Scan(&modelo, &prompt, &tools)
		if err != nil {
			fmt.Printf("  (sem agente configurado: %v)\n", err)
		} else {
			fmt.Printf("  agente: modelo=%s\n", modelo)
			fmt.Printf("  --- system_prompt (playbook) ---\n%s\n  --- fim do prompt ---\n", prompt)
			fmt.Printf("  mover_card.allowed_stages atual: %s\n", liberacaoAtual(tools))
		}

		// Etapas do funil (com sort, para saber o que vem depois da entrada).
		erows, err := db.Query(ctx,
			`SELECT p.name, s.name, s.id, s.sort FROM pipeline_stages s
			 JOIN pipelines p ON p.id = s.pipeline_id
			 WHERE s.account_id = $1 ORDER BY p.sort, s.sort`, c.id)
		if err != nil {
			return err
		}
		fmt.Println("  etapas (na ordem do funil):")
		for erows.Next() {
			var funil, etapa string
			var id uuid.UUID
			var sort int32
			if err := erows.Scan(&funil, &etapa, &id, &sort); err != nil {
				erows.Close()
				return err
			}
			fmt.Printf("    [%s] sort=%d  %q  id=%s\n", funil, sort, etapa, id)
		}
		erows.Close()
	}
	fmt.Printf("\n== %d conta(s) ==\n", len(contas))
	return nil
}

// liberacaoAtual resume o allowed_stages do tool mover_card num texto legível.
func liberacaoAtual(tools []byte) string {
	var ts []struct {
		Name          string `json:"name"`
		AllowedStages []struct {
			StageID string  `json:"stage_id"`
			Note    *string `json:"note"`
		} `json:"allowed_stages"`
	}
	if err := json.Unmarshal(tools, &ts); err != nil {
		return "(tools ilegível)"
	}
	for _, t := range ts {
		if t.Name != "mover_card" {
			continue
		}
		if len(t.AllowedStages) == 0 {
			return "VAZIO (a IA não move)"
		}
		var b strings.Builder
		for _, e := range t.AllowedStages {
			nota := ""
			if e.Note != nil {
				nota = *e.Note
			}
			fmt.Fprintf(&b, "\n    - %s → %q", e.StageID, nota)
		}
		return b.String()
	}
	return "(sem tool mover_card)"
}

// ---------------------------------------------------------------- diagnóstico

// diagnosticarTelefone rastreia, passo a passo, o que o resolvedor decide para
// um telefone: as conversas no banco, o que o Kommo devolve para cada variante
// de busca (com e sem o nono dígito), o veredito do casamento e o card final.
// É a ferramenta de "por que a varredura não corrigiu ESTE lead?".
func diagnosticarTelefone(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico, fabrica func(sub, token, contaID string) account.KommoClient, tel string) error {
	dig := digitos(tel)
	suf := dig
	if len(suf) > 8 {
		suf = suf[len(suf)-8:]
	}
	fmt.Printf("\n== Diagnóstico do telefone %s (sufixo de busca %s) ==\n\n", dig, suf)

	linhas, err := dbv1.New(db).DiagnosticarTelefoneV1(ctx, suf)
	if err != nil {
		return err
	}
	if len(linhas) == 0 {
		fmt.Println("nenhuma conversa com esse sufixo de telefone em nenhuma conta")
		return nil
	}

	for _, l := range linhas {
		lead := int64(0)
		if l.ExternalLeadID != nil {
			lead = *l.ExternalLeadID
		}
		fmt.Printf("conta %q (%s, sub %q)\n", l.ContaNome, l.AccountID, l.Subdomain)
		fmt.Printf("  conversa %s: tel %q chat %q lead_atual %d criada %s\n",
			l.ID, l.Phone, l.ChatID, lead, l.CreatedAt.Time.Format("2006-01-02"))

		dados, err := credenciais.Kommo(ctx, l.AccountID)
		if err != nil {
			fmt.Printf("  SEM credencial do Kommo (%v) — a varredura pula esta conta\n\n", err)
			continue
		}
		kc := fabrica(dados.Subdominio, dados.Token, l.AccountID.String())

		casados := map[int64]account.Contato{}
		for _, termo := range account.VariantesBusca(l.Phone) {
			pagina, err := kc.BuscarContatos(ctx, termo, 1)
			if err != nil {
				fmt.Printf("  busca %q → ERRO: %v\n", termo, err)
				continue
			}
			fmt.Printf("  busca %q → %d contato(s)\n", termo, len(pagina.Itens))
			for _, c := range pagina.Itens {
				casou := account.CasaTelefone(c.Telefone, l.Phone)
				fmt.Printf("    contato %d tel %q → casa com a conversa? %v\n", c.ExternoID, c.Telefone, casou)
				if casou {
					casados[c.ExternoID] = c
				}
			}
		}

		if len(casados) == 0 {
			fmt.Printf("  VEREDITO: nenhum contato casou — a varredura marca \"sem card no Kommo\" e não corrige\n\n")
			continue
		}

		var cards []account.Lead
		for id := range casados {
			leads, err := kc.LeadsDoContato(ctx, id)
			if err != nil {
				fmt.Printf("  cards do contato %d → ERRO: %v\n", id, err)
				continue
			}
			ids := make([]int64, 0, len(leads))
			for _, ld := range leads {
				ids = append(ids, ld.ExternoID)
			}
			fmt.Printf("  cards do contato %d → %v\n", id, ids)
			cards = append(cards, leads...)
		}
		if antigo, ok := account.MaisAntigo(cards); ok {
			if antigo.ExternoID == lead {
				fmt.Printf("  VEREDITO: card mais antigo = %d — a conversa JÁ está certa\n\n", antigo.ExternoID)
			} else {
				fmt.Printf("  VEREDITO: card mais antigo = %d — a varredura corrigiria %d → %d\n\n", antigo.ExternoID, lead, antigo.ExternoID)
			}
		} else {
			fmt.Printf("  VEREDITO: contato casou mas está sem cards — nada a apontar\n\n")
		}
	}
	return nil
}

func digitos(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// contemFiltro diz se um filtro está na lista de excludeMessages da instância.
func contemFiltro(lista []string, alvo string) bool {
	for _, f := range lista {
		if strings.EqualFold(strings.TrimSpace(f), alvo) {
			return true
		}
	}
	return false
}

// consertarFiltrosDeWebhook repõe os filtros de entrada nos webhooks que já
// estão registrados na instância, sem apagar nem criar nenhum.
//
// O que isto conserta, e por que importa: sem `wasSentByApi`, cada mensagem que
// a NOSSA API envia volta pelo webhook como `fromMe`. A ingestão trata mensagem
// nossa como intervenção humana e assume a conversa — e conversa assumida cala a
// IA até alguém devolver. Uma instância com um webhook sobrando sem filtro
// silencia o atendimento inteiro, uma conversa por vez, sem erro em lugar nenhum.
//
// `addUrlTypesMessages` volta a false pelo mesmo motivo do RegistrarWebhook: com
// ele ligado o provedor posta em .../messages/text, caminho que a API não serve,
// e toda mensagem do lead vira 404 silencioso.
//
// NÃO apaga webhook nenhum, de propósito. Um registro sobrando pode ser o de
// outra conta que compartilha a instância, e decidir isso não é trabalho de um
// script — é decisão de quem sabe qual número pertence a quem.
func consertarFiltrosDeWebhook(ctx context.Context, db *pgxpool.Pool, creds *credencial.Servico,
	log *slog.Logger, gravar bool,
) error {
	fmt.Printf("\n== Filtros dos webhooks — %s ==\n", modoTexto(gravar))

	rows, err := db.Query(ctx, `SELECT id, name FROM accounts ORDER BY name`)
	if err != nil {
		return err
	}
	type conta struct {
		id   uuid.UUID
		nome string
	}
	var contas []conta
	for rows.Next() {
		var c conta
		if err := rows.Scan(&c.id, &c.nome); err != nil {
			rows.Close()
			return err
		}
		contas = append(contas, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	provider := uazapi.New(log)
	// A mesma instância pode atender mais de uma conta; consertar duas vezes o
	// mesmo webhook é inofensivo, mas relatar duas vezes confunde a leitura.
	vistos := map[string]bool{}
	ok, jaBons, falhas := 0, 0, 0

	for _, c := range contas {
		dados, err := creds.Uazapi(ctx, c.id)
		if err != nil || dados.InstanceToken == "" {
			continue
		}
		cr := conversation.Credenciais{
			ContaID: c.id.String(), URLServidor: dados.URL,
			AdminToken: dados.AdminToken, InstanceToken: dados.InstanceToken,
		}
		estados, err := provider.ConsultarWebhook(ctx, cr)
		if err != nil {
			fmt.Printf("  [%s] não consegui ler os webhooks: %v\n", c.nome, err)
			falhas++
			continue
		}
		fmt.Printf("  [%s]\n", c.nome)
		for _, e := range estados {
			if vistos[e.ID] {
				continue
			}
			vistos[e.ID] = true

			faltaFiltro := !contemFiltro(e.ExcluiMensagens, "wasSentByApi")
			faltaGrupo := !contemFiltro(e.ExcluiMensagens, "isGroupYes")
			if !faltaFiltro && !faltaGrupo && !e.TipoNaURL && !e.EventoNaURL {
				fmt.Printf("      · %s — já está certo\n", e.URL)
				jaBons++
				continue
			}
			fmt.Printf("      · %s\n        filtros=%v tipoNaURL=%v → repor filtros\n",
				e.URL, e.ExcluiMensagens, e.TipoNaURL)
			if !gravar {
				continue
			}
			novo := e
			novo.ExcluiMensagens = uazapi.FiltrosDeEntradaPublicos()
			novo.TipoNaURL = false
			novo.EventoNaURL = false
			if err := provider.AtualizarWebhook(ctx, cr, novo); err != nil {
				fmt.Printf("        FALHOU: %v\n", err)
				falhas++
				continue
			}
			fmt.Printf("        corrigido\n")
			ok++
		}
	}
	fmt.Printf("\n  %d corrigido(s) · %d já certo(s) · %d falha(s)\n", ok, jaBons, falhas)
	if !gravar {
		fmt.Println("  Foi dry-run. Rode com -webhook-filtros -gravar para aplicar.")
	}
	return nil
}

// devolverConversasParaIA tira a marca de "assumida por humano" das conversas em
// que ninguém humano falou dentro da janela.
//
// Existe por causa de um efeito que se acumula em silêncio: toda mensagem nossa
// que volta pelo webhook marca a conversa como assumida, e conversa assumida
// cala a IA até alguém devolver na mão. Com o eco entrando por um webhook sem
// filtro, isso engoliu o atendimento inteiro de uma conta — 119 de 123
// conversas — sem um erro em lugar nenhum.
//
// A janela é a rede de segurança: conversa em que um atendente falou faz pouco
// fica de fora. Devolver essa colocaria a IA respondendo por cima de gente, que
// é pior do que deixar uma conversa parada.
func devolverConversasParaIA(ctx context.Context, db *pgxpool.Pool, janela time.Duration, gravar bool) error {
	fmt.Printf("\n== Devolver conversas para a IA — %s ==\n", modoTexto(gravar))
	fmt.Printf("  janela: sem mensagem humana nas últimas %s\n\n", janela)

	q := dbv1.New(db)
	alvos, err := q.ConversasAssumidasSemHumanoV1(ctx, pgtype.Interval{
		Microseconds: janela.Microseconds(), Valid: true,
	})
	if err != nil {
		return fmt.Errorf("listando as conversas assumidas: %w", err)
	}
	if len(alvos) == 0 {
		fmt.Println("  nenhuma conversa a devolver.")
		return nil
	}

	devolvidas, falhas := 0, 0
	for _, c := range alvos {
		quando := "sem mensagem"
		if c.LastMessageAt.Valid {
			quando = c.LastMessageAt.Time.Format("02/01 15:04")
		}
		fmt.Printf("  %s · %s · última mensagem %s\n", c.Name, c.Phone, quando)
		if !gravar {
			continue
		}
		if err := q.DevolverConversaParaIAV1(ctx, c.ID); err != nil {
			fmt.Printf("      FALHOU: %v\n", err)
			falhas++
			continue
		}
		devolvidas++
	}

	fmt.Printf("\n  %d conversa(s) na peneira · %d devolvida(s) · %d falha(s)\n", len(alvos), devolvidas, falhas)
	if !gravar {
		fmt.Println("  Foi dry-run. Rode com -devolver-conversas <janela> -gravar para aplicar.")
	}
	return nil
}

// marcarMidiaOrfa acha objeto no bucket sem produto apontando para ele.
//
// Órfão nasce de duas formas comuns: upload que o operador fez e não salvou, e
// produto cuja mídia foi trocada — a chave antiga fica sem dono. Nenhuma das
// duas dá erro, então isso se acumula em silêncio, cobrando armazenamento e
// guardando arquivo de cliente que já pediu para tirar.
//
// Só MARCA. Quem apaga é a regra de ciclo de vida do bucket, 90 dias depois, e
// essa separação é a rede: se esta varredura errar — banco fora do ar no meio da
// consulta, conta recém-criada — o arquivo tem três meses para alguém notar.
//
// E não marca o que subiu há pouco: um arquivo enviado e ainda não salvo é
// órfão de verdade neste instante, e apagá-lo seria apagar o trabalho de quem
// está com a tela aberta.
func marcarMidiaOrfa(ctx context.Context, db *pgxpool.Pool, bucket string, gravar bool) error {
	fmt.Printf("\n== Mídia órfã — %s ==\n", modoTexto(gravar))
	if strings.TrimSpace(bucket) == "" {
		return fmt.Errorf("MIDIA_BUCKET vazia: sem bucket não há o que varrer")
	}

	arm, err := armazenamento.Novo(ctx, bucket)
	if err != nil {
		return err
	}
	objetos, err := arm.Listar(ctx)
	if err != nil {
		return err
	}

	// As chaves em uso, de TODAS as contas: o bucket é um só, e um objeto é
	// órfão quando ninguém aponta para ele — não quando a conta dele não
	// aparece nesta consulta.
	emUso := map[string]bool{}
	rows, err := db.Query(ctx, `SELECT media_key FROM products WHERE media_key <> ''`)
	if err != nil {
		return fmt.Errorf("lendo as mídias em uso: %w", err)
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		emUso[k] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	const carencia = 7 * 24 * time.Hour
	agora := time.Now()
	marcados, recentes, bytes := 0, 0, int64(0)

	for _, o := range objetos {
		if emUso[o.Chave] {
			continue
		}
		if agora.Sub(o.CriadoEm) < carencia {
			recentes++
			continue
		}
		fmt.Printf("  órfã: %s (%.1f MB, de %s)\n", o.Chave,
			float64(o.Tamanho)/(1024*1024), o.CriadoEm.Format("02/01/2006"))
		bytes += o.Tamanho
		if !gravar {
			continue
		}
		if err := arm.MarcarOrfao(ctx, o.Chave); err != nil {
			fmt.Printf("      FALHOU: %v\n", err)
			continue
		}
		marcados++
	}

	fmt.Printf("\n  %d objeto(s) no bucket · %d em uso · %d recente(s) na carência · %.1f MB órfã(s)\n",
		len(objetos), len(emUso), recentes, float64(bytes)/(1024*1024))
	if gravar {
		fmt.Printf("  %d marcada(s); o bucket as expira 90 dias após a criação.\n", marcados)
	} else {
		fmt.Println("  Foi dry-run. Rode com -midia-orfa -gravar para marcar.")
	}
	return nil
}

// ressincronizarCatalogo relê os funis e etapas do Kommo e reescreve o espelho
// local de uma conta — o mesmo que o "Sincronizar" do painel faz, disponível
// aqui porque o conserto precisa acontecer sem alguém logar no painel do
// cliente.
//
// O caso que o motivou: as etapas de fechamento do Kommo (142 "Venda ganha",
// 143 "Venda perdida") têm o MESMO id em todos os funis, e o import antigo,
// casando só pelo id, movia a linha de um funil para o outro a cada passada —
// o funil que sincronizou primeiro ficava sem as duas. Corrigido o casamento,
// o espelho volta ao certo relendo a fonte.
func ressincronizarCatalogo(ctx context.Context, db *pgxpool.Pool, credenciais *credencial.Servico,
	fabrica func(sub, token, contaID string) account.KommoClient, motor *handlers.Servidor,
	conta uuid.UUID, gravar bool,
) error {
	fmt.Printf("\n== Ressincronizar catálogo (funis e etapas) da conta %s — %s ==\n\n", conta, modoTexto(gravar))

	antes, err := etapasPorFunil(ctx, db, conta)
	if err != nil {
		return err
	}
	fmt.Println("  ANTES (espelho local):")
	imprimirEtapasPorFunil(antes)

	dados, err := credenciais.Kommo(ctx, conta)
	if err != nil {
		return fmt.Errorf("credencial do Kommo: %w", err)
	}
	kc := fabrica(dados.Subdominio, dados.Token, conta.String())

	// O que o Kommo diz HOJE — é a fonte da verdade, e a comparação com o de
	// cima é o que o operador confere antes de mandar gravar.
	funis, err := kc.ListarFunis(ctx)
	if err != nil {
		return fmt.Errorf("listando funis no Kommo: %w", err)
	}
	fmt.Println("\n  NO KOMMO (fonte da verdade):")
	for _, f := range funis {
		if f.ExternoID == nil {
			continue
		}
		etapas, err := kc.ListarEtapas(ctx, *f.ExternoID)
		if err != nil {
			return fmt.Errorf("listando etapas do funil %q: %w", f.Nome, err)
		}
		nomes := make([]string, 0, len(etapas))
		for _, e := range etapas {
			ext := int64(0)
			if e.ExternoID != nil {
				ext = *e.ExternoID
			}
			nomes = append(nomes, fmt.Sprintf("%s(%d)", e.Nome, ext))
		}
		fmt.Printf("    [%s] %d etapa(s): %s\n", f.Nome, len(etapas), strings.Join(nomes, ", "))
	}

	if !gravar {
		fmt.Println("\nFoi dry-run. Confira o de→para acima e rode de novo com -gravar para aplicar.")
		return nil
	}

	nFunis, nEtapas, err := motor.RessincronizarFunisEEtapas(ctx, conta, kc)
	if err != nil {
		return err
	}
	fmt.Printf("\n  [OK] %d funil(is) e %d etapa(s) espelhados\n\n", nFunis, nEtapas)

	depois, err := etapasPorFunil(ctx, db, conta)
	if err != nil {
		return err
	}
	fmt.Println("  DEPOIS (espelho local):")
	imprimirEtapasPorFunil(depois)
	return nil
}

type funilComEtapas struct {
	funil  string
	etapas []string
}

func etapasPorFunil(ctx context.Context, db *pgxpool.Pool, conta uuid.UUID) ([]funilComEtapas, error) {
	rows, err := db.Query(ctx, `
		SELECT p.name, coalesce(s.name, ''), coalesce(s.external_id, 0)
		FROM pipelines p LEFT JOIN pipeline_stages s ON s.pipeline_id = p.id
		WHERE p.account_id = $1 ORDER BY p.sort, p.name, s.sort`, conta)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []funilComEtapas
	for rows.Next() {
		var funil, etapa string
		var ext int64
		if err := rows.Scan(&funil, &etapa, &ext); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].funil != funil {
			out = append(out, funilComEtapas{funil: funil})
		}
		if etapa != "" {
			out[len(out)-1].etapas = append(out[len(out)-1].etapas, fmt.Sprintf("%s(%d)", etapa, ext))
		}
	}
	return out, rows.Err()
}

func imprimirEtapasPorFunil(funis []funilComEtapas) {
	for _, f := range funis {
		fmt.Printf("    [%s] %d etapa(s): %s\n", f.funil, len(f.etapas), strings.Join(f.etapas, ", "))
	}
}
