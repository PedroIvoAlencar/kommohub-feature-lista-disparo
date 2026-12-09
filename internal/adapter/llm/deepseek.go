package llm

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// DeepSeek implementa agent.LLM contra a API da DeepSeek.
//
// A DeepSeek fala o Chat Completions da OpenAI — mesmas mensagens, mesmas
// ferramentas, mesmo tool_call_id — então o transporte (tentativas, backoff,
// mapeamento de erro) e a tradução de mensagens são os deste pacote. O que
// muda é o CORPO, e é por isso que este arquivo existe em vez de um
// NovoOpenAI com outra base: três diferenças de protocolo quebram o turno se
// forem ignoradas.
//
//  1. O raciocínio ("thinking") vem LIGADO por padrão. Com ferramentas e
//     raciocínio, a DeepSeek exige que o reasoning_content de cada resposta
//     volte em TODAS as requisições seguintes — senão 400. Nosso histórico é
//     remontado da tabela messages a cada turno; o raciocínio não está lá.
//     Então ele vai desligado, explícito, sempre — inclusive sem ferramentas,
//     porque ligado ele come o max_tokens (a intenção pede 5 tokens de
//     SIM/NAO e voltaria vazia, e a regra nunca casaria).
//  2. Não existe prompt_cache_key: o cache de prefixo é automático. Parâmetro
//     que a API não documenta não vai — "hoje ignora" não é contrato.
//  3. O uso de cache chega também como prompt_cache_hit_tokens.
//
// E uma diferença de forma: na DeepSeek o content da mensagem do assistente é
// OBRIGATÓRIO (pode ser null). A tradução da OpenAI omite content vazio — que
// é exatamente a mensagem de quem só chamou ferramenta. Ver
// mensagensParaDeepSeek.
type DeepSeek struct {
	c *OpenAI
}

var _ agent.LLM = (*DeepSeek)(nil)

// timeoutPorTentativaDeepSeek é menor que o da OpenAI: sob carga a DeepSeek
// segura a conexão aberta em vez de devolver 429, e com 90s por tentativa um
// turno podia levar quatro minutos e meio até desistir — com o lead esperando.
const timeoutPorTentativaDeepSeek = 60 * time.Second

// NovoDeepSeek monta o cliente. baseURL vazio cai no endpoint público.
func NovoDeepSeek(chave, baseURL string) *DeepSeek {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.deepseek.com"
	}
	return &DeepSeek{c: novoCliente(chave, baseURL, "a DeepSeek", agent.ErrChaveDeepSeekRecusada, timeoutPorTentativaDeepSeek)}
}

// ErrDeepSeekNaoTranscreve: a DeepSeek não tem endpoint de áudio. Quem roteia
// manda a transcrição para a OpenAI; chegar aqui é defeito de roteamento, e o
// erro diz isso em vez de um 404 anônimo.
var ErrDeepSeekNaoTranscreve = errors.New("a DeepSeek não transcreve áudio: a transcrição é sempre pela OpenAI")

func (d *DeepSeek) Completar(ctx context.Context, req agent.Requisicao) (agent.Resposta, error) {
	corpo := map[string]any{
		"model":       req.Modelo,
		"messages":    mensagensParaDeepSeek(req),
		"temperature": req.Temperatura,
	}
	// Raciocínio só quando alguém pede E não há ferramentas — ver o item 1 do
	// comentário do tipo. Com ferramentas o pedido é recusado aqui, antes de
	// virar um 400 da API no meio de uma conversa.
	pensamento := map[string]any{"type": "disabled"}
	if req.EsforcoDeRaciocinio != "" {
		if len(req.Ferramentas) > 0 {
			return agent.Resposta{}, errors.New("raciocínio com ferramentas na DeepSeek exige devolver o raciocínio em toda chamada seguinte, e o histórico do agente não o guarda")
		}
		pensamento = map[string]any{"type": "enabled", "reasoning_effort": req.EsforcoDeRaciocinio}
	}
	corpo["thinking"] = pensamento
	if req.MaxTokens > 0 {
		corpo["max_tokens"] = req.MaxTokens
	}
	if len(req.Ferramentas) > 0 {
		corpo["tools"] = ferramentasParaOpenAI(req.Ferramentas)
		if req.FerramentaObrigatoria != "" {
			corpo["tool_choice"] = map[string]any{"type": "function",
				"function": map[string]any{"name": req.FerramentaObrigatoria}}
		}
	}

	var resp struct {
		Choices []struct {
			Message struct {
				Content   string           `json:"content"`
				ToolCalls []toolCallOpenAI `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens         int `json:"prompt_tokens"`
			CompletionTokens     int `json:"completion_tokens"`
			PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
			PromptTokensDetails  struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := d.c.postJSON(ctx, "/chat/completions", corpo, &resp); err != nil {
		return agent.Resposta{}, err
	}
	if len(resp.Choices) == 0 {
		return agent.Resposta{}, errors.New("a DeepSeek não devolveu nenhuma resposta")
	}

	msg := resp.Choices[0].Message
	chamadas := make([]agent.Chamada, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		chamadas = append(chamadas, agent.Chamada{
			ID:         tc.ID,
			Ferramenta: tc.Function.Name,
			Argumentos: []byte(tc.Function.Arguments),
		})
	}
	cache := resp.Usage.PromptTokensDetails.CachedTokens
	if cache == 0 {
		cache = resp.Usage.PromptCacheHitTokens
	}
	return agent.Resposta{
		Texto:    msg.Content,
		Chamadas: chamadas,
		Uso: agent.Uso{
			TokensEntrada: resp.Usage.PromptTokens,
			TokensSaida:   resp.Usage.CompletionTokens,
			TokensCache:   cache,
			Modelo:        req.Modelo,
		},
	}, nil
}

// mensagemDeepSeek é a mensagem de chat com content SEMPRE presente. Ponteiro
// porque o assistente que só chamou ferramenta manda null, não "": é o que a
// API documenta como válido.
type mensagemDeepSeek struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"`
	ToolCalls  []toolCallOpenAI `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

// mensagensParaDeepSeek reaproveita a tradução da OpenAI — ordem, papéis,
// ContextoFinal no fim, amarração de tool_call_id — e só acerta o content. A
// tradução da OpenAI não é tocada: ela é o que as contas da OpenAI mandam.
func mensagensParaDeepSeek(req agent.Requisicao) []mensagemDeepSeek {
	origem := mensagensParaOpenAI(req)
	out := make([]mensagemDeepSeek, 0, len(origem))
	for _, m := range origem {
		conteudo := m.Content
		d := mensagemDeepSeek{Role: m.Role, Content: &conteudo, ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID}
		if m.Role == "assistant" && m.Content == "" && len(m.ToolCalls) > 0 {
			d.Content = nil
		}
		out = append(out, d)
	}
	return out
}

func (d *DeepSeek) Transcrever(context.Context, []byte, string) (string, error) {
	return "", ErrDeepSeekNaoTranscreve
}

// ModelosDisponiveis lista os modelos de chat que a chave enxerga.
func (d *DeepSeek) ModelosDisponiveis(ctx context.Context) ([]string, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := d.c.getModelos(ctx, &resp); err != nil {
		return nil, err
	}
	modelos := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		if strings.HasPrefix(m.ID, "deepseek-") {
			modelos = append(modelos, m.ID)
		}
	}
	return modelos, nil
}

func (d *DeepSeek) Verificar(ctx context.Context) error {
	return d.c.getModelos(ctx, nil)
}
