package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// Hermes implementa agent.LLM contra o LiteLLM do ambiente zielhub — os
// modelos da própria ZielHub (o Qwen local), que a página de integrações
// chama de Hermes.
//
// O LiteLLM fala o Chat Completions da OpenAI, então o transporte é o deste
// pacote. O corpo é o mínimo que todo servidor por trás dele aceita:
//
//  1. Só os parâmetros clássicos do Chat Completions (temperature, top_p,
//     presence_penalty, max_tokens, tools, tool_choice). Parâmetro da OpenAI
//     que o modelo local não tem (prompt_cache_key, reasoning_effort,
//     max_completion_tokens) vira 400 no LiteLLM sem drop_params.
//  2. content sempre presente, como na DeepSeek: os chat templates locais
//     recusam a mensagem do assistente sem ele.
//  3. O nome gravado leva o prefixo "hermes/" (é ele que escolhe o provedor);
//     o LiteLLM conhece só o apelido.
//
// E uma limpeza na volta: o Qwen pensa em voz alta entre <think> e </think>
// dentro do content. Aquilo não pode chegar ao lead.
//
// Duas exceções ao corpo mínimo, as duas pelo mesmo motivo: o modelo roda
// numa GPU só, que atende um pedido por vez, e o LocalAI por trás do LiteLLM
// gera sem limite quando ninguém pede um. O primeiro turno real da Sonhar
// (27/10) ficou sete minutos na GPU. Estourou o prazo de dois minutos do
// turno, o lead ficou sem resposta, e todo o resto da ZielHub ficou na fila
// atrás dele.
//
//  1. max_tokens vai sempre: o teto da conta, ou tetoPadraoHermes quando ela
//     não tem um.
//  2. reasoning_effort "none" desliga o pensamento por pedido no LocalAI. O
//     LiteLLM recusa o parâmetro para este modelo sem allowed_openai_params,
//     por isso os dois vão juntos. Servidor que recusa assim mesmo (400) leva
//     o pedido de novo sem eles, e a instalação fica marcada até o processo
//     reiniciar.
//
// E a amostragem que a Qwen recomenda para o modo sem pensamento (top_p 0.8,
// presence_penalty 1.5). Sem ela o Qwen quantizado entra em laço: na tarde de
// 27/10, 5 de 9 turnos da Sonhar foram até o teto, um minuto de GPU cada, e
// a mesma conversa falhou três vezes seguidas. A temperatura continua a da
// conta.
type Hermes struct {
	c *OpenAI
}

// tetoPadraoHermes cabe uma resposta de WhatsApp com folga e a chamada de
// ferramenta mais longa do agente. Numa GPU compartilhada, é também o que
// limita quanto tempo um turno segura a fila.
const tetoPadraoHermes = 1024

// pensamentoRecusado guarda as instalações (baseURL) que responderam 400 ao
// desligamento do pensamento. O cliente nasce a cada chamada; a lembrança
// precisa durar mais que ele, senão todo turno pagaria o 400 de novo.
var pensamentoRecusado sync.Map

var _ agent.LLM = (*Hermes)(nil)

// timeoutPorTentativaHermes é maior que o da OpenAI: o modelo local, numa GPU
// só, enfileira as conversas de todas as contas.
const timeoutPorTentativaHermes = 120 * time.Second

// BaseHermesPadrao é o LiteLLM do ambiente zielhub.
const BaseHermesPadrao = "https://ia.zielhub.com/v1"

// NovoHermes monta o cliente. baseURL vazio cai no LiteLLM da zielhub.
func NovoHermes(chave, baseURL string) *Hermes {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = BaseHermesPadrao
	}
	return &Hermes{c: novoCliente(chave, baseURL, "o Hermes", agent.ErrChaveHermesRecusada, timeoutPorTentativaHermes)}
}

// FabricaHermes é a fábrica dos binários: nula quando a instalação não tem o
// Hermes (HERMES_BASE_URL vazio) — é a ausência dela que esconde o card.
func FabricaHermes(baseURL string) func(chave string) agent.LLM {
	if strings.TrimSpace(baseURL) == "" {
		return nil
	}
	return func(chave string) agent.LLM { return NovoHermes(chave, baseURL) }
}

// apelidoNoLiteLLM tira o prefixo da casa do nome gravado.
func apelidoNoLiteLLM(modelo string) string {
	return strings.TrimPrefix(strings.TrimSpace(modelo), agent.PrefixoHermes)
}

func (h *Hermes) Completar(ctx context.Context, req agent.Requisicao) (agent.Resposta, error) {
	teto := req.MaxTokens
	if teto <= 0 {
		teto = tetoPadraoHermes
	}
	corpo := map[string]any{
		"model":            apelidoNoLiteLLM(req.Modelo),
		"messages":         mensagensParaDeepSeek(req),
		"temperature":      req.Temperatura,
		"top_p":            0.8,
		"presence_penalty": 1.5,
		"max_tokens":       teto,
	}
	_, recusado := pensamentoRecusado.Load(h.c.baseURL)
	if !recusado {
		corpo["reasoning_effort"] = "none"
		corpo["allowed_openai_params"] = []string{"reasoning_effort"}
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
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string           `json:"content"`
				ReasoningContent string           `json:"reasoning_content"`
				ToolCalls        []toolCallOpenAI `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int `json:"prompt_tokens"`
			CompletionTokens    int `json:"completion_tokens"`
			PromptTokensDetails struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	pedir := func() error { return h.c.postJSON(ctx, "/chat/completions", corpo, &resp) }
	err := pedir()
	var http400 erroHTTP
	if err != nil && !recusado && errors.As(err, &http400) && http400.status == http.StatusBadRequest {
		// Um 400 aqui pode ser o parâmetro ou o pedido em si. Só a segunda
		// tentativa, sem ele, diz qual dos dois: se passar, era o parâmetro.
		delete(corpo, "reasoning_effort")
		delete(corpo, "allowed_openai_params")
		if err = pedir(); err == nil {
			pensamentoRecusado.Store(h.c.baseURL, true)
		}
	}
	if err != nil {
		return agent.Resposta{}, err
	}
	if len(resp.Choices) == 0 {
		return agent.Resposta{}, errors.New("o Hermes não devolveu nenhuma resposta")
	}
	// Resposta que bateu no teto está pela metade: frase cortada, pensamento
	// sem fechamento ou argumento de ferramenta com JSON quebrado. Em 27/10
	// um lead da Sonhar recebeu 1024 tokens assim. Não entregar nada é melhor
	// que entregar isso. O teto pelo uso cobre o servidor que diz "stop" mesmo
	// cortando.
	msg := resp.Choices[0].Message
	if resp.Choices[0].FinishReason == "length" || (teto > 0 && resp.Usage.CompletionTokens >= teto) {
		return agent.Resposta{}, fmt.Errorf("o Hermes chegou ao teto de %d tokens sem terminar a resposta; nada foi enviado (%s)",
			teto, formaDoCorte(msg.Content, msg.ReasoningContent, len(msg.ToolCalls)))
	}

	chamadas := make([]agent.Chamada, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		chamadas = append(chamadas, agent.Chamada{
			ID:         tc.ID,
			Ferramenta: tc.Function.Name,
			Argumentos: []byte(tc.Function.Arguments),
		})
	}
	return agent.Resposta{
		Texto:    semPensamento(msg.Content),
		Chamadas: chamadas,
		Uso: agent.Uso{
			TokensEntrada: resp.Usage.PromptTokens,
			TokensSaida:   resp.Usage.CompletionTokens,
			TokensCache:   resp.Usage.PromptTokensDetails.CachedTokens,
			Modelo:        req.Modelo,
		},
	}, nil
}

var blocoDePensamento = regexp.MustCompile(`(?s)<think>.*?</think>`)

// semPensamento tira o raciocínio que o Qwen escreve no content. Quando o
// chat template abre o <think> por conta própria, só o fechamento chega:
// vale o que vem depois dele. Um <think> que nunca fecha é raciocínio até o
// fim, e nada dele pode chegar ao lead.
func semPensamento(texto string) string {
	texto = blocoDePensamento.ReplaceAllString(texto, "")
	if i := strings.LastIndex(texto, "</think>"); i >= 0 {
		texto = texto[i+len("</think>"):]
	}
	if i := strings.Index(texto, "<think>"); i >= 0 {
		texto = texto[:i]
	}
	return strings.TrimSpace(texto)
}

// formaDoCorte descreve a resposta cortada sem repetir o conteúdo, que é
// conversa de lead. Basta para separar as causas do corte: pensamento que
// escapou, laço de repetição ou chamada de ferramenta que não fechou.
func formaDoCorte(texto, raciocinio string, chamadas int) string {
	partes := []string{fmt.Sprintf("%d caracteres no texto", utf8.RuneCountInString(texto))}
	if raciocinio != "" {
		partes = append(partes, fmt.Sprintf("%d de raciocínio à parte", utf8.RuneCountInString(raciocinio)))
	}
	if strings.Contains(texto, "<think>") || strings.Contains(texto, "</think>") {
		partes = append(partes, "pensamento no texto")
	}
	if strings.Contains(texto, "<tool_call>") {
		partes = append(partes, "chamada de ferramenta escrita no texto")
	}
	if chamadas > 0 {
		partes = append(partes, fmt.Sprintf("%d chamadas de ferramenta", chamadas))
	}
	// O raciocínio sem marcação do Qwen sai em inglês; a resposta ao lead, não.
	if strings.Count(" "+strings.ToLower(texto)+" ", " the ") >= 3 {
		partes = append(partes, "texto em inglês")
	}
	if n := maiorRepeticao(texto); n >= 3 {
		partes = append(partes, fmt.Sprintf("um trecho se repete %d vezes", n))
	}
	return strings.Join(partes, ", ")
}

// maiorRepeticao conta quantas vezes aparece a sequência de oito palavras mais
// frequente do texto. Resposta normal fica em 1; laço passa de dezenas.
func maiorRepeticao(texto string) int {
	const tamanho = 8
	palavras := strings.Fields(texto)
	vistas := map[string]int{}
	maior := 0
	for i := 0; i+tamanho <= len(palavras); i++ {
		chave := strings.Join(palavras[i:i+tamanho], " ")
		vistas[chave]++
		maior = max(maior, vistas[chave])
	}
	return maior
}

// Transcrever usa o Whisper local que o LiteLLM serve, no mesmo formato da
// OpenAI. O pedido diz "whisper-1": a instalação mantém esse nome como apelido
// do Whisper dela, para qualquer cliente da OpenAI funcionar sem configuração.
func (h *Hermes) Transcrever(ctx context.Context, audio []byte, mimeType string) (string, error) {
	return h.c.Transcrever(ctx, audio, mimeType)
}

// ModelosDisponiveis lista os modelos de chat que a chave enxerga no LiteLLM,
// já com o prefixo da casa. Os que não conversam (embeddings, áudio,
// reordenação) ficam de fora: no seletor do agente seriam 400 no primeiro
// turno.
func (h *Hermes) ModelosDisponiveis(ctx context.Context) ([]string, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := h.c.getModelos(ctx, &resp); err != nil {
		return nil, err
	}
	modelos := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		id := strings.ToLower(m.ID)
		if m.ID == "" || strings.Contains(id, "embed") || strings.Contains(id, "whisper") ||
			strings.Contains(id, "tts") || strings.Contains(id, "rerank") {
			continue
		}
		modelos = append(modelos, agent.PrefixoHermes+m.ID)
	}
	return modelos, nil
}

func (h *Hermes) Verificar(ctx context.Context) error {
	return h.c.getModelos(ctx, nil)
}
