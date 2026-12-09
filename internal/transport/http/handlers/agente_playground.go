package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Playground do agente: roda o prompt da conta contra a OpenAI com mensagens de
// teste e devolve a resposta que o agente daria. Nada é gravado e nenhuma
// ferramenta é executada — é um ensaio.

// clientePlayground tem timeout maior que o de teste: uma resposta de chat
// demora mais que um ping.
var clientePlayground = &http.Client{Timeout: 30 * time.Second}

// RunAgentPlayground simula uma resposta do agente.
func (s *Servidor) RunAgentPlayground(ctx context.Context, req gen.RunAgentPlaygroundRequestObject) (gen.RunAgentPlaygroundResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || len(req.Body.Messages) == 0 {
		return nil, transport.BadRequest("Envie ao menos uma mensagem para simular.")
	}

	agente, err := s.q().BuscarAgenteV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.NotFound("Agente não configurado para esta conta.")
	}
	// O modelo vem ANTES da chave: a simulação pode sobrescrevê-lo, e é o
	// modelo que diz de qual provedor é a chave.
	modelo := agente.Model
	if req.Body.Model != nil && *req.Body.Model != "" {
		modelo = *req.Body.Model
	}
	rota, err := s.rotaDoModelo(ctx, req.AccountID, modelo)
	if errors.Is(err, agent.ErrSemChave) {
		return nil, transport.BadRequest(rota.orientacaoSemChave())
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	temperatura := float64(agente.Temperature)
	if req.Body.Temperature != nil {
		temperatura = *req.Body.Temperature
	}

	// system prompt do agente na frente, depois o histórico simulado.
	msgs := make([]chatMsg, 0, len(req.Body.Messages)+1)
	if agente.SystemPrompt != "" {
		msgs = append(msgs, chatMsg{Role: "system", Content: agente.SystemPrompt})
	}
	for _, m := range req.Body.Messages {
		msgs = append(msgs, chatMsg{Role: string(m.Role), Content: m.Content})
	}

	resp, err := s.chatDireto(ctx, rota, temperatura, 0, msgs)
	if err != nil {
		return nil, transport.Interno(err)
	}

	out := gen.PlaygroundResponse{
		Reply:     resp.reply,
		Model:     &modelo,
		ToolCalls: []gen.PlaygroundToolCall{},
	}
	if resp.tokensIn > 0 {
		ti := resp.tokensIn
		out.TokensIn = &ti
	}
	if resp.tokensOut > 0 {
		to := resp.tokensOut
		out.TokensOut = &to
	}
	return gen.RunAgentPlayground200JSONResponse(out), nil
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type respostaChat struct {
	reply     string
	tokensIn  int
	tokensOut int
}

func chamarChatOpenAI(ctx context.Context, base, chave, modelo string, temperatura float64, maxTokens int, msgs []chatMsg) (respostaChat, error) {
	corpoMap := map[string]any{
		"model":    modelo,
		"messages": msgs,
	}
	// Modelo de raciocínio (série o, família gpt-5) recusa temperature e usa
	// max_completion_tokens — mesmo desvio do turno, pela mesma regra do
	// domínio. GPT-4* segue como antes.
	if agent.UsaDialetoDeRaciocinio(modelo) {
		if maxTokens > 0 {
			corpoMap["max_completion_tokens"] = maxTokens
		}
	} else {
		corpoMap["temperature"] = temperatura
		// Sem teto a resposta cresce até o modelo cansar — e a cobrança é por
		// token de saída. Zero mantém o comportamento antigo (playground).
		if maxTokens > 0 {
			corpoMap["max_tokens"] = maxTokens
		}
	}
	corpo, _ := json.Marshal(corpoMap)
	// A resolução da base é a MESMA de NovoOpenAI: vazia cai no endpoint
	// público. A URL era fixa aqui, e OPENAI_BASE_URL valia para o turno do
	// agente mas não para o playground, os jobs de IA nem o classificador de
	// intenções — um gateway de LLM configurado cobria só metade do processo.
	if strings.TrimSpace(base) == "" {
		base = "https://api.openai.com/v1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(corpo))
	if err != nil {
		return respostaChat{}, err
	}
	req.Header.Set("Authorization", "Bearer "+chave)
	req.Header.Set("Content-Type", "application/json")

	resp, err := clientePlayground.Do(req)
	if err != nil {
		return respostaChat{}, errors.New("não foi possível falar com a OpenAI")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return respostaChat{}, errors.New("a chave da OpenAI foi recusada")
	}
	if resp.StatusCode != http.StatusOK {
		return respostaChat{}, errors.New("a OpenAI respondeu com erro")
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return respostaChat{}, errors.New("resposta da OpenAI em formato inesperado")
	}
	if len(parsed.Choices) == 0 {
		return respostaChat{}, errors.New("a OpenAI não devolveu resposta")
	}
	return respostaChat{
		reply:     parsed.Choices[0].Message.Content,
		tokensIn:  parsed.Usage.PromptTokens,
		tokensOut: parsed.Usage.CompletionTokens,
	}, nil
}
