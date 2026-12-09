package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/llm"
	"github.com/agenciabs7/kommohub/internal/adapter/mcp"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/banca"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	"github.com/agenciabs7/kommohub/internal/transport/http/handlers"
)

// Os modos da banca de modelos. Moram neste arquivo, e não no main.go, porque
// são outra coisa: não corrigem dado nenhum, e rodam com um pool que o
// Postgres impede de escrever.
//
// As flags são registradas na inicialização do pacote — antes de run()
// chamar flag.Parse — para não precisar mexer na lista do main.go.
var (
	bancaRodar       = flag.Bool("banca", false, "banca de modelos: reencena momentos reais das contas de -banca-contas em cada candidato e julga (SÓ LEITURA no banco; usa as chaves da PLATAFORMA)")
	bancaContas      = flag.String("banca-contas", "", "com -banca: ids das contas, separados por vírgula — obrigatório (a banca manda conversas mascaradas aos provedores)")
	bancaCandidatos  = flag.String("banca-candidatos", "atual,gpt-4o-mini,gpt-4o,gpt-4.1-mini,gpt-5.4-mini!low,gpt-5.6-luna!low,deepseek-flash,deepseek-v4-pro", "com -banca: candidatos (modelo, @temperatura e !esforço opcionais; 'atual' é o modelo de cada conta)")
	bancaJuizes      = flag.String("banca-juizes", "gpt-5.5,deepseek-v4-pro!high", "com -banca: juízes — de famílias diferentes, para expor a preferência de cada um pela própria")
	bancaFichas      = flag.String("banca-fichas", "gpt-4o,deepseek-v4-pro,deepseek-flash,deepseek-v4-pro!high", "com -banca: modelos da trilha de extração de ficha (vazio desliga a trilha)")
	bancaMomentos    = flag.Int("banca-momentos", 20, "com -banca: momentos por conta")
	bancaPorConversa = flag.Int("banca-por-conversa", 2, "com -banca: máximo de momentos de uma mesma conversa")
	bancaDias        = flag.Int("banca-dias", 30, "com -banca: janela, em dias, de onde sair os momentos")
	bancaFichasConta = flag.Int("banca-fichas-por-conta", 10, "com -banca: conversas com ficha preenchida por pessoa, por conta")
	bancaSemente     = flag.Int64("banca-semente", 42, "com -banca: semente do sorteio (a mesma semente dá a mesma amostra)")
	bancaOrcamento   = flag.Float64("banca-orcamento-usd", 20, "com -banca: teto de gasto em US$ — ao atingir, os momentos restantes ficam de fora e o relatório diz quantos")
	bancaParalelo    = flag.Int("banca-paralelo", 4, "com -banca: candidatos rodando ao mesmo tempo em cada momento")

	smokeProvedores = flag.Bool("smoke-provedores", false, "confere contra a API DE VERDADE o que o servidor de teste só supõe do protocolo da DeepSeek (e o dialeto do gpt-5); não toca no banco")
)

// modoDaBanca roda -banca ou -smoke-provedores quando pedidos. tratado=false
// devolve a vez aos outros modos.
func modoDaBanca(ctx context.Context, cfg *config.Config, log *slog.Logger) (tratado bool, err error) {
	switch {
	case *smokeProvedores:
		return true, smokeDosProvedores(ctx, cfg)
	case *bancaRodar:
		return true, rodarBanca(ctx, cfg, log)
	default:
		return false, nil
	}
}

func rodarBanca(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	var contas []uuid.UUID
	for _, c := range strings.Split(*bancaContas, ",") {
		if c = strings.TrimSpace(c); c == "" {
			continue
		}
		id, err := uuid.Parse(c)
		if err != nil {
			return fmt.Errorf("conta inválida em -banca-contas (%q): %w", c, err)
		}
		contas = append(contas, id)
	}
	if len(contas) == 0 {
		return errors.New("diga as contas com -banca-contas: a banca manda conversas (mascaradas) aos provedores, e isso nunca é o padrão")
	}
	candidatos, err := banca.LerCandidatos(*bancaCandidatos)
	if err != nil {
		return err
	}
	juizes, err := banca.LerCandidatos(*bancaJuizes)
	if err != nil {
		return err
	}
	var fichas []banca.Candidato
	if strings.TrimSpace(*bancaFichas) != "" {
		if fichas, err = banca.LerCandidatos(*bancaFichas); err != nil {
			return err
		}
	}
	if cfg.OpenAIAPIKey == "" || cfg.DeepSeekAPIKey == "" {
		return errors.New("a banca roda com as chaves da PLATAFORMA: defina OPENAI_API_KEY e DEEPSEEK_API_KEY (nunca usa a chave de um cliente)")
	}
	if cfg.SecretsKeyV1 == "" {
		return errors.New("SECRETS_KEY_V1 é obrigatória: a banca precisa abrir o catálogo MCP de cada conta")
	}

	// Segunda defesa: o Postgres recusa qualquer escrita deste pool.
	db, err := postgres.ConectarSomenteLeitura(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	abridor, err := crypto.NovoAbridorV1(cfg.SecretsKeyV1)
	if err != nil {
		return err
	}

	// Terceira defesa: um Servidor sem WhatsApp, sem Kommo, sem mídia e sem
	// voz. Só o que a cena e o catálogo precisam.
	motor := handlers.NovoServidor(handlers.Deps{
		Credenciais:     credencial.NovoServico(postgres.NovoCredencialRepoV1(db), abridor),
		CatalogoMCP:     mcp.New(log),
		NovoLLM:         func(chave string) agent.LLM { return llm.NovoOpenAI(chave, cfg.OpenAIBaseURL) },
		NovoLLMDeepSeek: func(chave string) agent.LLM { return llm.NovoDeepSeek(chave, cfg.DeepSeekBaseURL) },
		Pool:            db,
		Log:             log,
	})
	return motor.RodarBanca(ctx, handlers.BancaConfig{
		Contas: contas, Dias: *bancaDias, MomentosPorConta: *bancaMomentos, PorConversa: *bancaPorConversa,
		Semente: *bancaSemente, Candidatos: candidatos, Juizes: juizes,
		Fichas: fichas, FichasPorConta: *bancaFichasConta,
		ChaveOpenAI: cfg.OpenAIAPIKey, ChaveDeepSeek: cfg.DeepSeekAPIKey,
		OrcamentoUSD: *bancaOrcamento, Paralelo: *bancaParalelo,
	}, os.Stdout)
}

// smokeDosProvedores confere contra a API de verdade o que os servidores de
// teste só SUPÕEM do protocolo. É o portão antes de qualquer conta de cliente
// ir para a DeepSeek: um servidor de teste prova que mandamos o que achamos
// certo; só a API prova que ela aceita.
func smokeDosProvedores(ctx context.Context, cfg *config.Config) error {
	var falhas []string
	conferir := func(nome string, err error) {
		if err != nil {
			fmt.Printf("FALHOU  %s: %v\n", nome, err)
			falhas = append(falhas, nome)
			return
		}
		fmt.Printf("ok      %s\n", nome)
	}

	if cfg.DeepSeekAPIKey == "" {
		return errors.New("defina DEEPSEEK_API_KEY para o smoke")
	}
	ds := llm.NovoDeepSeek(cfg.DeepSeekAPIKey, cfg.DeepSeekBaseURL)
	ctxS, cancelar := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelar()

	modelos, err := ds.ModelosDisponiveis(ctxS)
	if err == nil {
		for _, quer := range []string{"deepseek-flash", "deepseek-v4-pro"} {
			if !slices.Contains(modelos, quer) {
				err = fmt.Errorf("%s não está na lista da chave: %v", quer, modelos)
			}
		}
	}
	conferir("/models lista deepseek-flash e deepseek-v4-pro", err)

	for _, modelo := range []string{"deepseek-flash", "deepseek-v4-pro"} {
		smokeDoModelo(ctxS, ds, modelo, conferir)
	}

	if cfg.OpenAIAPIKey != "" {
		oa := llm.NovoOpenAI(cfg.OpenAIAPIKey, cfg.OpenAIBaseURL)
		r, err := oa.Completar(ctxS, agent.Requisicao{Modelo: "gpt-5.4-mini", Temperatura: 0.7, MaxTokens: 2000,
			EsforcoDeRaciocinio: "low", Sistema: "Responda em uma frase.",
			Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "qual a capital da Paraíba?"}}})
		if err == nil && strings.TrimSpace(r.Texto) == "" {
			err = errors.New("resposta vazia")
		}
		conferir("gpt-5.4-mini no dialeto de raciocínio (sem temperature, com esforço)", err)
	}

	if len(falhas) > 0 {
		return fmt.Errorf("%d conferência(s) falharam: %s", len(falhas), strings.Join(falhas, "; "))
	}
	fmt.Println("todas as conferências passaram")
	return nil
}

func smokeDoModelo(ctx context.Context, ds agent.LLM, modelo string, conferir func(string, error)) {
	ferramenta := agent.Ferramenta{Nome: "buscar_produtos", Descricao: "Consulta o catálogo de produtos da loja.",
		Schema: json.RawMessage(`{"type":"object","properties":{"consulta":{"type":"string"}},"required":["consulta"]}`)}
	turno := agent.Requisicao{
		Modelo: modelo, Temperatura: 0.7, MaxTokens: 300,
		Sistema:               "Você atende uma loja de colchões no WhatsApp. Consulte o catálogo antes de afirmar qualquer produto.",
		Historico:             []agent.Fala{{Papel: agent.PapelLead, Texto: "vocês têm colchão queen?"}},
		Ferramentas:           []agent.Ferramenta{ferramenta},
		FerramentaObrigatoria: "buscar_produtos",
		ContextoFinal:         "HOJE é terça-feira, 22/09/2026. Você está falando com Ana.",
	}

	// 1. Ferramenta forçada, raciocínio desligado, contexto como system no fim.
	r, err := ds.Completar(ctx, turno)
	if err == nil && (len(r.Chamadas) == 0 || r.Chamadas[0].Ferramenta != "buscar_produtos" || !json.Valid(r.Chamadas[0].Argumentos)) {
		err = fmt.Errorf("esperava a chamada forçada de buscar_produtos com argumentos JSON; veio texto=%q chamadas=%+v", r.Texto, r.Chamadas)
	}
	conferir(modelo+": tool_choice forçado com raciocínio desligado", err)
	if err != nil {
		return
	}

	// 2. A volta: assistente só com a chamada (content null), o resultado, e o
	// contexto de novo no fim — exatamente o que o laço do agente manda.
	volta := turno
	volta.FerramentaObrigatoria = ""
	volta.Historico = append(append([]agent.Fala(nil), turno.Historico...),
		agent.Fala{Papel: agent.PapelAgente, Chamadas: r.Chamadas},
		agent.Fala{Papel: agent.PapelFerramenta, ChamadaID: r.Chamadas[0].ID, Texto: `{"results":[{"nome":"Colchão Conforto Casal","preco":1599}]}`},
	)
	r2, err := ds.Completar(ctx, volta)
	if err == nil && strings.TrimSpace(r2.Texto) == "" {
		err = fmt.Errorf("a volta com o resultado da ferramenta não produziu texto (chamadas=%+v)", r2.Chamadas)
	}
	conferir(modelo+": ida e volta de ferramenta (assistente sem texto + tool + system no fim)", err)

	// 3. A intenção: cinco tokens de SIM/NAO. Com raciocínio ligado, volta vazio.
	r3, err := ds.Completar(ctx, agent.Requisicao{Modelo: modelo, MaxTokens: 5,
		Sistema:   "Responda apenas SIM ou NAO.",
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "A mensagem 'quero comprar hoje' mostra intenção de compra?"}}})
	if err == nil && strings.TrimSpace(r3.Texto) == "" {
		err = errors.New("resposta vazia com max_tokens 5")
	}
	conferir(modelo+": classificador de intenção (max_tokens 5)", err)

	// 4. A extração: JSON pedido no prompt, sem response_format.
	r4, err := ds.Completar(ctx, agent.Requisicao{Modelo: modelo,
		Sistema:   `Extraia da conversa o tamanho do colchão. Responda SOMENTE com JSON: {"tamanho":"...","trecho":"..."}`,
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "<conversa>\nLEAD: quero um colchão queen\n</conversa>"}}})
	if err == nil {
		i, j := strings.Index(r4.Texto, "{"), strings.LastIndex(r4.Texto, "}")
		if i < 0 || j <= i || !json.Valid([]byte(r4.Texto[i:j+1])) {
			err = fmt.Errorf("a extração não voltou em JSON: %q", r4.Texto)
		}
	}
	conferir(modelo+": extração em JSON", err)

	// 5. Raciocínio ligado sem ferramentas — o que a extração pode usar.
	r5, err := ds.Completar(ctx, agent.Requisicao{Modelo: modelo, EsforcoDeRaciocinio: "low",
		Sistema: "Responda em uma frase.", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "quanto é 17 x 23?"}}})
	if err == nil && strings.TrimSpace(r5.Texto) == "" {
		err = errors.New("resposta vazia com raciocínio ligado")
	}
	conferir(modelo+": raciocínio ligado sem ferramentas", err)

	// Informativo: o cache de prefixo pega na segunda chamada igual?
	if r6, err := ds.Completar(ctx, turno); err == nil {
		fmt.Printf("info    %s: cache na repetição = %d de %d tokens de entrada\n", modelo, r6.Uso.TokensCache, r6.Uso.TokensEntrada)
	}
}
