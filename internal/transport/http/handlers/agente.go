package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Agente de IA: configuração, versões do prompt, modelos e ferramentas.

// GetAgent devolve a configuração do agente da conta.
func (s *Servidor) GetAgent(ctx context.Context, req gen.GetAgentRequestObject) (gen.GetAgentResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	// Garante em vez de buscar: conta sem linha em ai_agents devolvia 500 e a
	// tela do agente simplesmente não abria. Na v1 a linha vinha pronta de fora;
	// numa instalação nova ninguém a cria, e sem ela nem salvar adianta — toda
	// escrita do agente é UPDATE.
	a, err := s.q().GarantirAgenteV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.GetAgent200JSONResponse(paraAgenteV1(a)), nil
}

// paraAgenteV1 mapeia a config do agente para o contrato.
func paraAgenteV1(a dbv1.AiAgent) gen.Agent {
	inicio, fim, tz := a.BusinessStart, a.BusinessEnd, a.Timezone
	teto := int(a.MaxTokensResposta)
	provedor := gen.ModelProvider(agent.ProvedorDoModelo(a.Model))
	return gen.Agent{
		AccountID:       a.AccountID,
		Active:          a.Active,
		Model:           a.Model,
		ModelProvider:   &provedor,
		Temperature:     float64(a.Temperature),
		SystemPrompt:    a.SystemPrompt,
		DebounceSeconds: int(a.DebounceSeconds),
		MaxToolCalls:    int(a.MaxToolCalls),
		OptOutWords:     a.OptOutWords,
		AllowedStages:   a.AllowedStages,
		BusinessStart:   &inicio,
		BusinessEnd:     &fim,
		Timezone:        &tz,
		// Dias úteis não existem como coluna no v1 (lacuna 7). Segunda a sexta.
		BusinessDays:           []int{1, 2, 3, 4, 5},
		ResponderForaDoHorario: &a.ResponderForaDoHorario,
		RitmoResposta:          (*gen.AgentRitmoResposta)(&a.RitmoResposta),
		MaxTokensResposta:      &teto,
		IgnorarFalaAutomatica:  &a.IgnorarFalaAutomatica,
	}
}

// ListAgentVersions lista o histórico de versões do prompt.
func (s *Servidor) ListAgentVersions(ctx context.Context, req gen.ListAgentVersionsRequestObject) (gen.ListAgentVersionsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	versoes, err := s.q().ListarVersoesAgenteV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}

	// A "versão" no v1 é texto ("v1", "v3"); o contrato quer int. Deriva a ordem.
	itens := make([]gen.AgentVersion, 0, len(versoes))
	for i, v := range versoes {
		numero := len(versoes) - i // mais recente primeiro = número maior
		av := gen.AgentVersion{
			ID:        v.ID,
			Version:   numero,
			Body:      v.Body,
			CreatedAt: quandoContrato(v.CreatedAt),
		}
		if v.Note != "" {
			nota := v.Note
			av.Note = &nota
		}
		if v.Author != "" {
			nomeAutor := v.Author
			av.AuthorName = &nomeAutor
		}
		itens = append(itens, av)
	}
	return gen.ListAgentVersions200JSONResponse(gen.AgentVersionPage{
		Items: itens, Total: int64(len(itens)), Page: 1, PerPage: len(itens), HasNext: false,
	}), nil
}

// catalogoModelos é a lista curada de modelos da OpenAI. Os GPT-4* usam o Chat
// Completions clássico (temperature + tools); os de raciocínio (série o,
// família gpt-5) usam o dialeto próprio (sem temperature,
// max_completion_tokens), que o adapter já sabe falar
// (agent.UsaDialetoDeRaciocinio) — por isso entram no seletor.
var catalogoModelos = []gen.AgentModel{
	modelo("gpt-4.1", "GPT-4.1"),
	modelo("gpt-4.1-mini", "GPT-4.1 mini"),
	modelo("gpt-4.1-nano", "GPT-4.1 nano"),
	modelo("gpt-4o", "GPT-4o"),
	modelo("gpt-4o-mini", "GPT-4o mini"),
	modelo("chatgpt-4o-latest", "GPT-4o (mais recente)"),
	modelo("gpt-4-turbo", "GPT-4 Turbo"),
	modelo("gpt-4", "GPT-4"),
	modelo("gpt-3.5-turbo", "GPT-3.5 Turbo"),
	modelo("o4-mini", "o4-mini (raciocínio)"),
	modelo("o3", "o3 (raciocínio)"),
	modelo("o3-mini", "o3-mini (raciocínio)"),
	modelo("o1", "o1 (raciocínio)"),
	modelo("o1-mini", "o1-mini (raciocínio)"),
}

// catalogoDeepSeek é a lista da DeepSeek. Curada e sem lista ao vivo, de
// propósito: a DeepSeek troca e aposenta nomes de modelo em meses (os
// deepseek-chat/reasoner viraram V4 e foram desligados em julho de 2026), e
// um modelo que some da lista ao vivo sumiria do seletor de uma conta que o
// usa. Entra sempre — o painel desabilita quando a conta não tem chave.
var catalogoDeepSeek = []gen.AgentModel{
	modelo("deepseek-flash", "DeepSeek Flash (V4.1)"),
	modelo("deepseek-v4-pro", "DeepSeek V4 Pro"),
}

// dataDeSnapshot casa o sufixo de data dos modelos fixados (gpt-4o-2024-08-06).
// O seletor mostra os apelidos rolantes (gpt-4o), não cada foto datada.
var dataDeSnapshot = regexp.MustCompile(`20\d\d`)

// ListAgentModels popula o seletor de modelos. A base é o catálogo curado — o
// que garante um seletor cheio mesmo sem chave própria. Quando a conta tem a
// própria chave da OpenAI, a lista REAL dessa chave entra por cima: assim
// aparecem todos os modelos de chat que a conta acessa, inclusive os novos, sem
// depender de a gente atualizar o catálogo.
func (s *Servidor) ListAgentModels(ctx context.Context, req gen.ListAgentModelsRequestObject) (gen.ListAgentModelsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	fonte := gen.CredentialSourceGlobal
	modelos := append([]gen.AgentModel(nil), catalogoModelos...)
	var nota *string

	chave, err := s.credenciais.OpenAI(ctx, req.AccountID)
	switch {
	case errors.Is(err, credencial.ErrNaoConfigurada) || s.novoLLM == nil:
		n := "Catálogo padrão. Configure a chave da OpenAI desta conta em Configurações › Inteligência artificial para ver todos os modelos que ela acessa."
		nota = &n
	case err != nil:
		return nil, transport.Interno(err)
	default:
		ids, err := s.novoLLM(chave).ModelosDisponiveis(ctx)
		if err != nil {
			n := "Não consegui listar os modelos da chave da conta agora; mostrando o catálogo padrão."
			nota = &n
			break
		}
		modelos = mesclarModelos(modelos, ids)
		fonte = gen.CredentialSourceAccount
	}

	modelos = append(modelos, catalogoDeepSeek...)
	modelos = append(modelos, s.modelosDoHermes(ctx, req.AccountID)...)
	return gen.ListAgentModels200JSONResponse(gen.AgentModelsResponse{
		Source: fonte,
		Note:   nota,
		Models: modelos,
	}), nil
}

// modelosDoHermes são os modelos do LiteLLM que a chave da conta enxerga — só
// com o Hermes ligado na conta. Ao vivo, porque a lista é da ZielHub e muda
// quando ela sobe um modelo. Sem resposta do Hermes, o modelo que o agente já
// usa continua no seletor: sumir da lista não pode parecer troca de modelo.
func (s *Servidor) modelosDoHermes(ctx context.Context, contaID uuid.UUID) []gen.AgentModel {
	if !s.hermesNaInstalacao() {
		return nil
	}
	ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: slugHermes})
	if err != nil || !ligada {
		return nil
	}
	var ids []string
	if chave, _, err := s.chaveHermes(ctx, contaID); err == nil {
		ctx, cancelar := context.WithTimeout(ctx, 8*time.Second)
		defer cancelar()
		if lista, err := s.novoLLMHermes(chave).ModelosDisponiveis(ctx); err == nil {
			ids = lista
		} else {
			s.log.WarnContext(ctx, "modelos do Hermes não listados", "conta", contaID, "err", err)
		}
	}
	if a, err := s.q().BuscarAgenteV1(ctx, contaID); err == nil &&
		agent.ProvedorDoModelo(a.Model) == agent.ProvedorHermes && !slices.Contains(ids, a.Model) {
		ids = append(ids, a.Model)
	}
	out := make([]gen.AgentModel, 0, len(ids))
	for _, id := range ids {
		out = append(out, modelo(id, "Hermes · "+strings.TrimPrefix(id, agent.PrefixoHermes)))
	}
	return out
}

// mesclarModelos acrescenta ao catálogo os modelos que a chave expõe e que
// ainda não estão listados, mantendo só os utilizáveis no turno de texto.
func mesclarModelos(base []gen.AgentModel, ids []string) []gen.AgentModel {
	tem := make(map[string]bool, len(base))
	for _, m := range base {
		tem[m.ID] = true
	}
	extras := make([]gen.AgentModel, 0)
	for _, id := range ids {
		if tem[id] || !modeloDeChatUsavel(id) {
			continue
		}
		tem[id] = true
		extras = append(extras, modelo(id, id))
	}
	sort.Slice(extras, func(i, j int) bool { return extras[i].ID < extras[j].ID })
	return append(base, extras...)
}

// modeloDeChatUsavel filtra a lista bruta da OpenAI para o que serve ao turno:
// só a família GPT de texto. Fora ficam as variantes de áudio/realtime/
// transcrição/imagem/busca/embedding, a série de raciocínio (não tem prefixo
// gpt-, então já cai fora) e as fotos datadas — o apelido rolante já está no
// catálogo.
func modeloDeChatUsavel(id string) bool {
	if !strings.HasPrefix(id, "gpt-") && id != "chatgpt-4o-latest" && !agent.UsaDialetoDeRaciocinio(id) {
		return false
	}
	if dataDeSnapshot.MatchString(id) {
		return false
	}
	for _, ruim := range []string{"audio", "realtime", "transcribe", "tts", "image", "search", "embedding", "moderation", "instruct"} {
		if strings.Contains(id, ruim) {
			return false
		}
	}
	return true
}

// ListAgentTools lista as ferramentas do agente (do jsonb ai_agents.tools).
func (s *Servidor) ListAgentTools(ctx context.Context, req gen.ListAgentToolsRequestObject) (gen.ListAgentToolsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	a, err := s.q().GarantirAgenteV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	tools := ferramentasDoAgente(a.Tools)
	s.preencherRotulosEtapas(ctx, req.AccountID, tools)
	// `enabled` é a chave; `offered` é o que sobra depois das exigências de cada
	// ferramenta. Sem os dois, o painel mostrava a chave verde numa ferramenta
	// que o modelo nunca recebia.
	tools = s.anotarDisponibilidade(ctx, req.AccountID, tools)
	return gen.ListAgentTools200JSONResponse(tools), nil
}

// preencherRotulosEtapas denormaliza o nome da etapa nas allowed_stages de
// mover_card (o contrato promete stage_label reescrito pelo servidor). O front
// mostra o nome sem precisar cruzar ids.
func (s *Servidor) preencherRotulosEtapas(ctx context.Context, contaID uuid.UUID, tools []gen.AgentTool) {
	nomePorID := map[uuid.UUID]string{}
	carregou := false
	for i := range tools {
		if tools[i].Name != "mover_card" || len(tools[i].AllowedStages) == 0 {
			continue
		}
		if !carregou {
			todas, _ := s.q().ListarTodasEtapasV1(ctx, contaID)
			for _, e := range todas {
				nomePorID[e.ID] = e.Name
			}
			carregou = true
		}
		for j := range tools[i].AllowedStages {
			if nome, ok := nomePorID[tools[i].AllowedStages[j].StageID]; ok {
				n := nome
				tools[i].AllowedStages[j].StageLabel = &n
			}
		}
	}
}

// ferramentasDoAgente monta o conjunto efetivo: o CATÁLOGO é a fonte de
// nome, rótulo, descrição de fábrica e writes; o jsonb `tools` (formato do v1)
// guarda só o que o operador mudou — ligado/desligado e descrição customizada.
// Sem o merge, a default_description derivava do salvo (restaurar o padrão
// devolvia o próprio texto editado) e ferramenta nova do catálogo nunca
// aparecia para contas com jsonb antigo.
func ferramentasDoAgente(raw json.RawMessage) []gen.AgentTool {
	var doV1 []struct {
		Name        string                  `json:"name"`
		Label       string                  `json:"label"`
		Description string                  `json:"description"`
		Enabled     *bool                   `json:"enabled"`
		Writes      bool                    `json:"writes"`
		Etapas      []gen.AgentAllowedStage `json:"allowed_stages"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &doV1)
	}

	guardadas := map[string]int{}
	for i, t := range doV1 {
		guardadas[t.Name] = i
	}

	out := catalogoDeFerramentas()
	noCatalogo := map[string]bool{}
	for i := range out {
		noCatalogo[out[i].Name] = true
		g, ok := guardadas[out[i].Name]
		if !ok {
			continue
		}
		if doV1[g].Enabled != nil {
			out[i].Enabled = *doV1[g].Enabled
		}
		if d := doV1[g].Description; d != "" && !eraDescricaoDeFabrica(out[i].Name, d) {
			out[i].Description = d
		}
		out[i].AllowedStages = doV1[g].Etapas
	}

	// Ferramenta guardada que o catálogo não conhece (dado do v1) não some:
	// entra como está, com a própria descrição valendo de padrão.
	for _, t := range doV1 {
		if noCatalogo[t.Name] {
			continue
		}
		hab := t.Enabled == nil || *t.Enabled
		out = append(out, gen.AgentTool{
			Name: t.Name, Label: coalesce(t.Label, t.Name),
			Description: t.Description, DefaultDescription: t.Description,
			Enabled: hab, Writes: t.Writes,
		})
	}
	return out
}

// descricoesDeFabricaAnteriores são textos que já foram o padrão de uma
// ferramenta. Salvar QUALQUER ajuste de ferramenta (ligar, desligar, liberar
// etapa) grava a descrição efetiva de todas no jsonb — inclusive a de fábrica
// que o operador nunca tocou —, e a conta fica presa ao padrão do dia em que
// clicou. Foi assim que a ordem antiga de mandar o link seguiu valendo em
// contas medidas depois da correção. Texto idêntico a um padrão antigo não é
// personalização: vale o padrão de hoje. Texto escrito pelo operador continua
// valendo. A gravação não muda — o mesmo jsonb é lido pela v1.
var descricoesDeFabricaAnteriores = map[string][]string{
	"buscar_produtos": {
		// 0217a84 (01/09)
		"Consulta o catálogo de produtos do sistema externo da conta e traz preço, estoque e " +
			"disponibilidade atuais. Use antes de afirmar qualquer coisa sobre um produto — o que " +
			"este catálogo responder vale mais que o histórico da conversa.",
		// 16b9592 (11/09)
		"Consulta o catálogo de produtos do sistema externo da conta e traz preço, estoque, " +
			"disponibilidade atuais e o LINK da página de cada item. Use antes de afirmar qualquer " +
			"coisa sobre um produto — o que este catálogo responder vale mais que o histórico da " +
			"conversa. Ao apresentar um item, mande o link dele junto: quem pediu informação já " +
			"quer o link, então não pergunte se pode enviar.",
	},
}

func eraDescricaoDeFabrica(ferramenta, descricao string) bool {
	for _, d := range descricoesDeFabricaAnteriores[ferramenta] {
		if descricao == d {
			return true
		}
	}
	return false
}

func catalogoDeFerramentas() []gen.AgentTool {
	def := func(nome, label, desc string, escreve bool) gen.AgentTool {
		return gen.AgentTool{Name: nome, Label: label, Description: desc, DefaultDescription: desc, Enabled: true, Writes: escreve}
	}
	return []gen.AgentTool{
		def("mover_card", "Mover card", "Move o lead para outra etapa do funil.", true),
		def("preencher_campo", "Preencher campo", "Preenche um campo da ficha do lead com o que extraiu da conversa.", true),
		def("adicionar_tag", "Adicionar tag", "Adiciona uma tag ao lead.", true),
		def("criar_nota", "Escrever nota no card",
			"Registra no histórico do card, em uma ou duas frases, o que ficou combinado ou apurado nesta conversa. "+
				"Quem trabalha o lead lê o card, não o painel — escreva o que essa pessoa precisa saber antes de ligar.", true),
		def("enviar_produto", "Enviar produto",
			"Manda ao lead a foto, o vídeo ou o arquivo de um produto do catálogo. "+
				"Use quando o lead pedir para ver, ou quando mostrar for mais claro que descrever.", false),
		// Só o que a ferramenta traz e quando usar. Regra de conduta sobre o
		// link (mandar na primeira vez, não repetir, não pedir licença) mora no
		// código — na nota do resultado e no contexto do lead —, porque esta
		// descrição o operador edita e congela no jsonb (ver
		// descricoesDeFabricaAnteriores). A prioridade sobre o histórico vale
		// para FATOS do produto: dita sem ressalva, ela também passava por
		// cima de "este link o lead já recebeu".
		def("buscar_produtos", "Buscar produtos (MCP)",
			"Consulta o catálogo de produtos do sistema externo da conta e traz preço, estoque e "+
				"disponibilidade atuais — e, quando o catálogo tiver, o link da página de cada item. "+
				"Use antes de afirmar qualquer coisa sobre um produto: em preço, estoque, disponibilidade "+
				"e características, o que este catálogo responder vale mais que o histórico da conversa.", false),
		def("detalhes_do_produto", "Detalhes do produto (MCP)",
			"Traz um item do catálogo externo por inteiro — categoria, tamanhos, preço e características — "+
				"pelo código ou identificador que veio na busca. Use para confirmar um item antes de afirmar algo sobre ele.", false),
		def("remover_tag", "Remover tag", "Tira uma tag do lead, mantendo as outras.", true),
		def("encerrar_conversa", "Encerrar conversa",
			"Fecha o atendimento quando o assunto termina. A IA para de responder, e a conversa reabre sozinha se o lead escrever de novo.", false),
		def("criar_tarefa", "Criar tarefa",
			"Abre uma tarefa no card para alguém dar seguimento. Use quando algo precisa de ação humana em data marcada; "+
				"não cria se o card já tiver tarefa em aberto.", true),
		def("agendar_followup", "Agendar follow-up", "Coloca o lead numa sequência de reengajamento.", false),
		def("notificar_equipe", "Notificar equipe", "Avisa a equipe sobre algo que precisa de atenção.", false),
		def("passar_para_humano", "Passar para humano", "Escala a conversa para um atendente.", false),
	}
}

func coalesce(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func modelo(id, label string) gen.AgentModel {
	l, tools := label, true
	provedor := gen.ModelProvider(agent.ProvedorDoModelo(id))
	return gen.AgentModel{ID: id, Label: &l, SupportsTools: &tools, Provider: &provedor}
}
