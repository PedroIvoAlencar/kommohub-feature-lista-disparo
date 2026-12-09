// Package agent modela o atendente de IA: sua configuração, suas ferramentas e
// o turno de conversa que ele executa.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// LLM é o modelo de linguagem — OpenAI ou DeepSeek, conforme o modelo que a
// conta escolheu (ver ProvedorDoModelo). A interface é o que deixou a DeepSeek
// entrar sem reescrever o pipeline.
type LLM interface {
	// Completar roda um turno de conversa e devolve a resposta ou as ferramentas
	// que o modelo quer executar.
	Completar(ctx context.Context, req Requisicao) (Resposta, error)

	// Transcrever converte áudio em texto. O lead manda áudio o tempo todo, e
	// sem isso metade da conversa some do contexto.
	Transcrever(ctx context.Context, audio []byte, mimeType string) (string, error)

	// ModelosDisponiveis lista o que a chave da conta consegue usar.
	// O painel popula o seletor com isto — a v1 já faz assim e está certo:
	// oferecer um modelo que a chave não acessa só gera erro na primeira mensagem.
	ModelosDisponiveis(ctx context.Context) ([]string, error)

	// Verificar testa se a chave funciona, para o botão "Testar" das configurações.
	Verificar(ctx context.Context) error
}

// Requisicao é um turno completo enviado ao modelo.
type Requisicao struct {
	Modelo      string
	Temperatura float64
	Sistema     string
	Historico   []Fala
	// Ferramentas traz só as habilitadas na conta. Uma ferramenta desligada não
	// é oferecida ao modelo — ele não consegue usá-la nem que o prompt peça.
	Ferramentas []Ferramenta
	MaxTokens   int

	// ContextoFinal é o que MUDA a cada chamada — a data de hoje, a origem do
	// lead. Vai para o fim da lista de mensagens, e não para o fim do prompt do
	// sistema, por causa do cache de prompt da OpenAI: o cache casa o maior
	// PREFIXO idêntico, então qualquer coisa variável no começo invalida tudo
	// que vem depois. Com a data no prompt do sistema, o prefixo mudava a cada
	// minuto e nada era reaproveitado.
	ContextoFinal string

	// ChaveDeCache agrupa as chamadas que compartilham o mesmo prefixo — na
	// prática, o id da conta. Todas as conversas de uma conta têm o mesmo
	// playbook e as mesmas ferramentas; dizer isso à OpenAI aumenta a chance de
	// caírem na mesma máquina, onde o cache está quente.
	ChaveDeCache string

	// FerramentaObrigatoria FORÇA o modelo a chamar esta ferramenta nesta
	// requisição (tool_choice) — é obrigação, não pedido; instrução no prompt o
	// modelo pode ignorar. Vale para UMA chamada: quem roda o laço de voltas
	// limpa o campo depois da primeira, senão o modelo nunca produz texto.
	FerramentaObrigatoria string

	// EsforcoDeRaciocinio pede raciocínio explícito ("low", "high"...). Vazio
	// não manda nada — é o comportamento de sempre, e é o que todo turno de
	// produção usa. Existe para a banca comparar modelos de raciocínio no
	// esforço em que rodariam no WhatsApp, e para a extração de ficha, que não
	// tem ferramentas e por isso pode pensar sem o custo de devolver o
	// raciocínio em toda chamada seguinte (a regra da DeepSeek).
	EsforcoDeRaciocinio string
}

// Fala é uma mensagem no histórico enviado ao modelo.
type Fala struct {
	Papel Papel
	Texto string
	// ChamadaID amarra o resultado de uma ferramenta à chamada que o modelo fez.
	ChamadaID string
	Chamadas  []Chamada
}

type Papel string

const (
	PapelSistema    Papel = "system"
	PapelLead       Papel = "user"
	PapelAgente     Papel = "assistant"
	PapelFerramenta Papel = "tool"
)

// Ferramenta é o que o agente tem permissão de fazer no Kommo e no WhatsApp.
type Ferramenta struct {
	Nome string
	// Descricao é o texto que o MODELO lê para decidir quando usar. Ela é
	// editável no painel porque afinar esse texto é o principal ajuste fino do
	// comportamento do agente — mais eficaz, na prática, que mexer no prompt.
	Descricao string
	// Schema é o JSON Schema dos parâmetros.
	Schema json.RawMessage
	// Escreve marca as ferramentas que alteram o CRM. O painel destaca essas,
	// e o playground se recusa a executá-las.
	Escreve bool
}

// Resposta é o que o modelo devolveu.
type Resposta struct {
	Texto    string
	Chamadas []Chamada
	Uso      Uso
}

// Chamada é uma ferramenta que o modelo quer executar.
type Chamada struct {
	ID         string
	Ferramenta string
	Argumentos json.RawMessage
}

// Uso é o consumo do turno. Alimenta a tabela ai_usage e o corte por orçamento.
//
// A v1 tem o alerta de "orçamento excedido" nas preferências de notificação e
// nenhum rastreio de custo por trás — é a lacuna 8 do plano. Por isso o Uso
// não é opcional aqui: toda resposta do modelo carrega o que custou.
type Uso struct {
	TokensEntrada int
	TokensSaida   int
	Modelo        string

	// TokensCache é quanto da entrada veio do cache de prompt, cobrado pela
	// metade. Sem medir isto não dá para afirmar que o cache está funcionando —
	// ele é automático e silencioso, e a única evidência é este número.
	TokensCache int
}

// ---------------------------------------------------------------- guardas

// Guardas são as condições que precisam valer antes de gastar um token.
//
// Na v1 estas checagens estão espalhadas pelo código. Reuni-las num tipo torna
// possível responder "por que a IA não respondeu esse lead?" olhando um lugar só.
type Guardas struct {
	AgenteAtivo       bool
	ConversaPausada   bool
	AtendimentoHumano bool
	DentroDoHorario   bool
	LeadPediuParar    bool
	DentroDoOrcamento bool
	PassaNoFiltro     bool
}

// Bloqueio devolve o motivo pelo qual o turno não deve rodar, ou nil se pode.
func (g Guardas) Bloqueio() error {
	switch {
	case !g.AgenteAtivo:
		return ErrAgenteDesligado
	case g.ConversaPausada:
		return ErrConversaPausada
	case g.AtendimentoHumano:
		return ErrAtendimentoHumano
	case g.LeadPediuParar:
		return ErrOptOut
	case !g.PassaNoFiltro:
		return ErrForaDoFiltro
	case !g.DentroDoOrcamento:
		return ErrOrcamentoExcedido
	case !g.DentroDoHorario:
		return ErrForaDoHorario
	}
	return nil
}

var (
	ErrAgenteDesligado   = errors.New("agente desligado nesta conta")
	ErrConversaPausada   = errors.New("IA pausada nesta conversa")
	ErrAtendimentoHumano = errors.New("conversa assumida por um atendente")
	ErrOptOut            = errors.New("lead pediu para não receber mensagens")
	ErrForaDoFiltro      = errors.New("lead não se encaixa no filtro de atendimento")
	ErrOrcamentoExcedido = errors.New("orçamento mensal de IA esgotado")

	// ErrForaDoHorario é diferente dos outros: não descarta o turno, agenda para
	// a abertura do próximo dia útil. A v1 promete isso na interface
	// ("fora do horário, a IA agenda a resposta") sem implementar de forma visível.
	ErrForaDoHorario = errors.New("fora do horário de atendimento")

	// ErrSemChave é o 409 que o painel traduz em "configure a chave da OpenAI".
	ErrSemChave = errors.New("conta sem chave da OpenAI configurada")
)

// ---------------------------------------------------------------- horário

// Expediente é a janela de atendimento da conta.
//
// Os dias da semana estão aqui porque a v1 mostra "Segunda a sexta (dias úteis)
// — configurável em breve" como texto fixo (lacuna 7). Na v2 é configurável.
type Expediente struct {
	Inicio time.Duration // desde a meia-noite
	Fim    time.Duration
	Dias   []time.Weekday
	Fuso   *time.Location
}

// Aberto diz se o expediente está aberto no instante dado.
func (e Expediente) Aberto(t time.Time) bool {
	if e.Fuso != nil {
		t = t.In(e.Fuso)
	}

	diaVale := false
	for _, d := range e.Dias {
		if d == t.Weekday() {
			diaVale = true
			break
		}
	}
	if !diaVale {
		return false
	}

	agora := time.Duration(t.Hour())*time.Hour +
		time.Duration(t.Minute())*time.Minute

	return agora >= e.Inicio && agora < e.Fim
}

// ProximaAbertura devolve quando o expediente reabre depois de t.
// É o horário em que o turno adiado deve ser reagendado.
func (e Expediente) ProximaAbertura(t time.Time) time.Time {
	if e.Fuso != nil {
		t = t.In(e.Fuso)
	}
	if len(e.Dias) == 0 {
		return t
	}

	// Procura no próprio dia primeiro, depois nos sete seguintes.
	for i := range 8 {
		dia := t.AddDate(0, 0, i)

		vale := false
		for _, d := range e.Dias {
			if d == dia.Weekday() {
				vale = true
				break
			}
		}
		if !vale {
			continue
		}

		abertura := time.Date(dia.Year(), dia.Month(), dia.Day(), 0, 0, 0, 0, dia.Location()).
			Add(e.Inicio)

		if abertura.After(t) {
			return abertura
		}
	}
	return t
}
