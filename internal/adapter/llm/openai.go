// Package llm implementa a porta agent.LLM contra a API da OpenAI.
//
// O turno do agente (function-calling) vive aqui: o modelo recebe as ferramentas
// habilitadas da conta e devolve texto ou as chamadas que quer executar. Quem
// executa as chamadas — mirando o card mais antigo antes de tocar o Kommo — é o
// worker, não este pacote: aqui é só a conversa com o modelo.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// OpenAI fala com a API de uma conta. A chave é por conta — cada cliente traz a
// sua — então o cliente é montado por conta, não uma vez no processo.
type OpenAI struct {
	chave   string
	baseURL string
	http    *http.Client

	// rotulo e semChave existem porque o transporte deste cliente também
	// carrega a DeepSeek (ver deepseek.go), que fala o mesmo Chat Completions.
	// A mensagem de erro vai para o histórico da regra e para o log que alguém
	// lê amanhã — "a OpenAI respondeu 400" numa conta que está na DeepSeek
	// manda a investigação para o lugar errado.
	rotulo   string
	semChave error
}

var _ agent.LLM = (*OpenAI)(nil)

// NovoOpenAI monta o cliente. baseURL vazio cai no endpoint público — a config
// da conta pode apontar para um gateway/compatível (Azure, proxy) sem recompilar.
func NovoOpenAI(chave, baseURL string) *OpenAI {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.openai.com/v1"
	}
	// Este relógio vale POR TENTATIVA, não pela operação: quem limita o total
	// é o contexto de quem chamou. A separação importa porque a chamada não é
	// stream — o cabeçalho só chega quando a resposta INTEIRA está pronta — e
	// com 60s a extração de ficha de conversa longa estourava antes de a
	// OpenAI terminar de escrever, perdendo aquele lead até a passada
	// seguinte.
	return novoCliente(chave, baseURL, "a OpenAI", agent.ErrSemChave, timeoutPorTentativa)
}

// novoCliente monta o transporte compartilhado com a DeepSeek.
func novoCliente(chave, baseURL, rotulo string, semChave error, timeout time.Duration) *OpenAI {
	return &OpenAI{
		chave:    chave,
		baseURL:  strings.TrimRight(baseURL, "/"),
		http:     &http.Client{Timeout: timeout},
		rotulo:   rotulo,
		semChave: semChave,
	}
}

const (
	timeoutPorTentativa = 90 * time.Second

	// Três tentativas cobrem o soluço passageiro sem virar teimosia: o que falha
	// três vezes seguidas não é rede, é problema de verdade — e insistir mais
	// só atrasa os outros leads da mesma passada.
	tentativasOpenAI = 3
)

// esperaAntesDeRepetir cresce entre as tentativas para não empurrar a mesma
// rajada contra uma API que acabou de dizer 429.
func esperaAntesDeRepetir(tentativa int) time.Duration {
	switch tentativa {
	case 1:
		return 2 * time.Second
	default:
		return 6 * time.Second
	}
}

// ---------------------------------------------------------------- Completar

func (c *OpenAI) Completar(ctx context.Context, req agent.Requisicao) (agent.Resposta, error) {
	corpo := map[string]any{
		"model":    req.Modelo,
		"messages": mensagensParaOpenAI(req),
	}
	// Os modelos de raciocínio (série o, família gpt-5) falam num dialeto
	// diferente do Chat Completions: RECUSAM temperature (só aceitam o default)
	// e usam max_completion_tokens no lugar de max_tokens. Mandar do jeito
	// antigo derruba a resposta inteira — então quem escolhe um deles no
	// seletor precisa deste desvio. Os GPT-4* seguem exatamente como antes.
	if agent.UsaDialetoDeRaciocinio(req.Modelo) {
		if req.MaxTokens > 0 {
			corpo["max_completion_tokens"] = req.MaxTokens
		}
		// Só quando alguém pede. Sem o campo, a OpenAI usa o esforço padrão
		// do modelo — que é o que toda conta de produção sempre teve.
		if req.EsforcoDeRaciocinio != "" {
			corpo["reasoning_effort"] = req.EsforcoDeRaciocinio
		}
	} else {
		corpo["temperature"] = req.Temperatura
		if req.MaxTokens > 0 {
			corpo["max_tokens"] = req.MaxTokens
		}
	}
	if len(req.Ferramentas) > 0 {
		corpo["tools"] = ferramentasParaOpenAI(req.Ferramentas)
		if req.FerramentaObrigatoria != "" {
			corpo["tool_choice"] = map[string]any{"type": "function",
				"function": map[string]any{"name": req.FerramentaObrigatoria}}
		}
	}
	// Agrupa as chamadas que dividem o mesmo prefixo. Não liga o cache — ele é
	// automático acima de 1024 tokens — mas melhora o roteamento para a máquina
	// onde aquele prefixo já está quente.
	if req.ChaveDeCache != "" {
		corpo["prompt_cache_key"] = req.ChaveDeCache
	}

	var resp struct {
		Choices []struct {
			Message struct {
				Content   string           `json:"content"`
				ToolCalls []toolCallOpenAI `json:"tool_calls"`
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
	if err := c.postJSON(ctx, "/chat/completions", corpo, &resp); err != nil {
		return agent.Resposta{}, err
	}
	if len(resp.Choices) == 0 {
		return agent.Resposta{}, fmt.Errorf("%s não devolveu nenhuma resposta", c.rotulo)
	}

	msg := resp.Choices[0].Message
	chamadas := make([]agent.Chamada, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		chamadas = append(chamadas, agent.Chamada{
			ID:         tc.ID,
			Ferramenta: tc.Function.Name,
			Argumentos: json.RawMessage(tc.Function.Arguments),
		})
	}
	return agent.Resposta{
		Texto:    msg.Content,
		Chamadas: chamadas,
		Uso: agent.Uso{
			TokensEntrada: resp.Usage.PromptTokens,
			TokensSaida:   resp.Usage.CompletionTokens,
			TokensCache:   resp.Usage.PromptTokensDetails.CachedTokens,
			Modelo:        req.Modelo,
		},
	}, nil
}

type toolCallOpenAI struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type mensagemOpenAI struct {
	Role       string           `json:"role"`
	Content    string           `json:"content,omitempty"`
	ToolCalls  []toolCallOpenAI `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

// mensagensParaOpenAI traduz o histórico do domínio no formato de chat da OpenAI.
// O system prompt entra na frente; a resposta de uma ferramenta amarra pelo
// tool_call_id à chamada que a pediu.
func mensagensParaOpenAI(req agent.Requisicao) []mensagemOpenAI {
	msgs := make([]mensagemOpenAI, 0, len(req.Historico)+1)
	if strings.TrimSpace(req.Sistema) != "" {
		msgs = append(msgs, mensagemOpenAI{Role: "system", Content: req.Sistema})
	}
	for _, f := range req.Historico {
		m := mensagemOpenAI{Role: papelParaOpenAI(f.Papel)}
		switch f.Papel {
		case agent.PapelFerramenta:
			m.ToolCallID = f.ChamadaID
			m.Content = f.Texto
		case agent.PapelAgente:
			m.Content = f.Texto
			for _, ch := range f.Chamadas {
				tc := toolCallOpenAI{ID: ch.ID, Type: "function"}
				tc.Function.Name = ch.Ferramenta
				tc.Function.Arguments = string(ch.Argumentos)
				m.ToolCalls = append(m.ToolCalls, tc)
			}
		default:
			m.Content = f.Texto
		}
		msgs = append(msgs, m)
	}
	// O que varia entra por último. É a regra do cache de prompt: prefixo
	// idêntico é o que se reaproveita, então instrução estática na frente e
	// dado do momento no fim.
	if strings.TrimSpace(req.ContextoFinal) != "" {
		msgs = append(msgs, mensagemOpenAI{Role: "system", Content: req.ContextoFinal})
	}
	return msgs
}

func papelParaOpenAI(p agent.Papel) string {
	switch p {
	case agent.PapelSistema:
		return "system"
	case agent.PapelAgente:
		return "assistant"
	case agent.PapelFerramenta:
		return "tool"
	default:
		return "user"
	}
}

func ferramentasParaOpenAI(fs []agent.Ferramenta) []map[string]any {
	out := make([]map[string]any, 0, len(fs))
	for _, f := range fs {
		funcao := map[string]any{"name": f.Nome, "description": f.Descricao}
		if len(f.Schema) > 0 {
			funcao["parameters"] = f.Schema
		}
		out = append(out, map[string]any{"type": "function", "function": funcao})
	}
	return out
}

// ---------------------------------------------------------------- Transcrever

func (c *OpenAI) Transcrever(ctx context.Context, audio []byte, mimeType string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", "whisper-1")
	// A dica de idioma vale muito em nota de voz curta: sem ela o Whisper
	// detecta o idioma nos primeiros segundos, e um "oi, tudo bem?" com ruído
	// de rua vira espanhol ou inglês com frequência. Todo o produto atende em
	// português do Brasil.
	_ = w.WriteField("language", "pt")
	arquivo, err := w.CreateFormFile("file", nomeDeAudio(mimeType))
	if err != nil {
		return "", fmt.Errorf("montando o áudio para transcrição: %w", err)
	}
	if _, err := arquivo.Write(audio); err != nil {
		return "", fmt.Errorf("escrevendo o áudio para transcrição: %w", err)
	}
	_ = w.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/audio/transcriptions", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.chave)
	req.Header.Set("Content-Type", w.FormDataContentType())

	bruto, err := c.enviar(req)
	if err != nil {
		return "", err
	}
	var resp struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(bruto, &resp); err != nil {
		return "", fmt.Errorf("a transcrição veio num formato inesperado: %w", err)
	}
	return resp.Text, nil
}

// nomeDeAudio dá ao arquivo uma extensão que a OpenAI reconhece — ela decide o
// formato pela extensão do nome no multipart, não pelo Content-Type.
func nomeDeAudio(mimeType string) string {
	switch {
	case strings.Contains(mimeType, "ogg"), strings.Contains(mimeType, "opus"):
		return "audio.ogg"
	case strings.Contains(mimeType, "mpeg"), strings.Contains(mimeType, "mp3"):
		return "audio.mp3"
	case strings.Contains(mimeType, "wav"):
		return "audio.wav"
	case strings.Contains(mimeType, "m4a"), strings.Contains(mimeType, "mp4"):
		return "audio.m4a"
	default:
		return "audio.ogg" // o WhatsApp manda ogg/opus na esmagadora maioria
	}
}

// ---------------------------------------------------------------- modelos/verificação

func (c *OpenAI) ModelosDisponiveis(ctx context.Context) ([]string, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.getModelos(ctx, &resp); err != nil {
		return nil, err
	}
	modelos := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		// Só os modelos de chat interessam ao agente; a lista bruta traz embeddings,
		// tts, whisper etc.
		if strings.HasPrefix(m.ID, "gpt-") || strings.HasPrefix(m.ID, "o1") || strings.HasPrefix(m.ID, "o3") {
			modelos = append(modelos, m.ID)
		}
	}
	return modelos, nil
}

func (c *OpenAI) Verificar(ctx context.Context) error {
	return c.getModelos(ctx, nil)
}

// ---------------------------------------------------------------- transporte

func (c *OpenAI) postJSON(ctx context.Context, caminho string, corpo, destino any) error {
	payload, err := json.Marshal(corpo)
	if err != nil {
		return fmt.Errorf("montando o corpo de %s: %w", caminho, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+caminho, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.chave)
	req.Header.Set("Content-Type", "application/json")

	bruto, err := c.enviar(req)
	if err != nil {
		return err
	}
	if destino == nil {
		return nil
	}
	if err := json.Unmarshal(bruto, destino); err != nil {
		return fmt.Errorf("%s respondeu %s num formato inesperado: %w", c.rotulo, caminho, err)
	}
	return nil
}

// getModelos é o único GET das duas APIs: a lista de modelos, que também
// serve para verificar a chave sem gastar token.
func (c *OpenAI) getModelos(ctx context.Context, destino any) error {
	const caminho = "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+caminho, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.chave)

	bruto, err := c.enviar(req)
	if err != nil {
		return err
	}
	if destino == nil {
		return nil
	}
	if err := json.Unmarshal(bruto, destino); err != nil {
		return fmt.Errorf("%s respondeu %s num formato inesperado: %w", c.rotulo, caminho, err)
	}
	return nil
}

// enviar faz a viagem, repetindo o que é falha passageira.
//
// Sem repetir, um timeout de uma chamada perdia a reavaliação daquele lead até a
// próxima passada — foi o que tirou 8 leads de 3.690 do "tudo certo" em 12/08,
// e num deles a mesma falha se repetiu cinco horas seguidas.
func (c *OpenAI) enviar(req *http.Request) ([]byte, error) {
	var ultimo error
	for tentativa := 1; ; tentativa++ {
		if tentativa > 1 {
			if err := rebobinar(req); err != nil {
				return nil, ultimo
			}
		}
		bruto, repetivel, err := c.umaViagem(req)
		if err == nil || !repetivel || tentativa >= tentativasOpenAI {
			return bruto, err
		}
		ultimo = err
		// Contexto morto no meio da espera devolve a causa REAL da falha, não
		// "context canceled" — é essa mensagem que vai para o histórico da regra
		// e é ela que alguém vai ler amanhã.
		if dormir(req.Context(), esperaAntesDeRepetir(tentativa)) != nil {
			return nil, ultimo
		}
	}
}

// umaViagem faz uma tentativa e diz se vale repetir. 401 vira o "sem chave" do
// provedor — é o que o painel traduz em "configure a chave".
func (c *OpenAI) umaViagem(req *http.Request) (bruto []byte, repetivel bool, err error) {
	resp, err := c.http.Do(req)
	if err != nil {
		// Falha de transporte — timeout, conexão recusada, DNS. Nada foi
		// processado do outro lado, então repetir é seguro.
		return nil, true, fmt.Errorf("não foi possível falar com %s: %w", c.rotulo, err)
	}
	defer func() { _ = resp.Body.Close() }()

	bruto, _ = io.ReadAll(io.LimitReader(resp.Body, 8<<20))

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, false, c.semChave
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return bruto, false, nil
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
		// 429 e 5xx são "tente de novo em instantes". Já 400 e 404 se repetem
		// idênticos: insistir neles só queima cota.
		return nil, true, erroHTTP{c.rotulo, resp.StatusCode, detalhe(bruto)}
	default:
		return nil, false, erroHTTP{c.rotulo, resp.StatusCode, detalhe(bruto)}
	}
}

// erroHTTP é a resposta não-2xx do provedor. O status fica à mão de quem
// precisa reagir a ele — o Hermes refaz o pedido sem o desligamento do
// pensamento quando o servidor recusa o parâmetro com 400.
type erroHTTP struct {
	rotulo  string
	status  int
	detalhe string
}

func (e erroHTTP) Error() string {
	return fmt.Sprintf("%s respondeu HTTP %d: %s", e.rotulo, e.status, e.detalhe)
}

// rebobinar devolve o corpo ao início para a próxima tentativa. Quem consumiu o
// Reader na primeira viagem foi o http.Client, e sem isto a segunda mandaria
// corpo vazio — a falha mais silenciosa que existe, porque a API responde 400
// como se a culpa fosse do pedido.
func rebobinar(req *http.Request) error {
	if req.GetBody == nil {
		return nil // GET não tem corpo para rebobinar
	}
	corpo, err := req.GetBody()
	if err != nil {
		return err
	}
	req.Body = corpo
	return nil
}

func dormir(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func detalhe(corpo []byte) string {
	t := strings.Join(strings.Fields(string(corpo)), " ")
	if len(t) > 200 {
		return t[:200] + "…"
	}
	if t == "" {
		return "sem detalhes"
	}
	return t
}
