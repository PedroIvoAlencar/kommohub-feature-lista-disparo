package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// servidorDeepSeekFiel responde como a DeepSeek responde — inclusive RECUSANDO
// o que ela recusa. Um servidor que aceita tudo provaria só que mandamos o que
// mandamos; este prova que o que mandamos passa pelas regras da API:
//
//   - com tools e raciocínio ligado (o padrão quando "thinking" não vem), toda
//     mensagem de assistente precisa carregar reasoning_content → senão 400;
//   - a mensagem de assistente precisa ter "content" (pode ser null) → senão 400.
type servidorDeepSeekFiel struct {
	mu       sync.Mutex
	corpos   []map[string]any
	status   int
	resposta string
}

func (s *servidorDeepSeekFiel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	bruto, _ := io.ReadAll(r.Body)
	if r.Method == http.MethodGet && r.URL.Path == "/models" {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"deepseek-flash"},{"id":"deepseek-v4-pro"},{"id":"algo-que-nao-e-chat"}]}`)
		return
	}
	var corpo map[string]any
	_ = json.Unmarshal(bruto, &corpo)
	s.mu.Lock()
	s.corpos = append(s.corpos, corpo)
	status, resposta := s.status, s.resposta
	s.mu.Unlock()

	if status != 0 {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":{"message":"recusado pelo teste"}}`)
		return
	}
	pensando := true
	if th, ok := corpo["thinking"].(map[string]any); ok && th["type"] == "disabled" {
		pensando = false
	}
	msgs, _ := corpo["messages"].([]any)
	for _, m := range msgs {
		msg, _ := m.(map[string]any)
		if msg["role"] != "assistant" {
			continue
		}
		if _, ok := msg["content"]; !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Failed to deserialize the JSON body: missing field content"}}`)
			return
		}
		if _, temTools := corpo["tools"]; temTools && pensando {
			if _, ok := msg["reasoning_content"]; !ok {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"message":"Missing reasoning_content field in the assistant message"}}`)
				return
			}
		}
	}
	if resposta == "" {
		resposta = `{"choices":[{"message":{"role":"assistant","content":"Temos sim!"}}],"usage":{"prompt_tokens":1200,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":1024},"prompt_cache_hit_tokens":1024,"prompt_cache_miss_tokens":176}}`
	}
	_, _ = io.WriteString(w, resposta)
}

func (s *servidorDeepSeekFiel) ultimo(t *testing.T) map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.corpos) == 0 {
		t.Fatal("nenhuma requisição chegou à DeepSeek")
	}
	return s.corpos[len(s.corpos)-1]
}

func novoServidorDeepSeek(t *testing.T) (*servidorDeepSeekFiel, *DeepSeek) {
	t.Helper()
	fake := &servidorDeepSeekFiel{}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return fake, NovoDeepSeek("sk-ds", srv.URL)
}

// requisicaoDoTurno é o turno como o agente monta: ferramenta obrigatória,
// chave de cache, contexto no fim e uma volta de ferramenta no histórico —
// com a mensagem do assistente SEM texto, só com a chamada.
func requisicaoDoTurno() agent.Requisicao {
	return agent.Requisicao{
		Modelo: "deepseek-flash", Temperatura: 0.5, MaxTokens: 300,
		Sistema: "Você atende a loja.",
		Historico: []agent.Fala{
			{Papel: agent.PapelLead, Texto: "tem queen?"},
			{Papel: agent.PapelAgente, Chamadas: []agent.Chamada{{ID: "call_1", Ferramenta: "buscar_produtos", Argumentos: json.RawMessage(`{"consulta":"queen"}`)}}},
			{Papel: agent.PapelFerramenta, ChamadaID: "call_1", Texto: `{"results":[]}`},
		},
		Ferramentas:           []agent.Ferramenta{{Nome: "buscar_produtos", Descricao: "Consulta o catálogo.", Schema: json.RawMessage(`{"type":"object"}`)}},
		ContextoFinal:         "HOJE é terça-feira.",
		ChaveDeCache:          "conta-abc",
		FerramentaObrigatoria: "buscar_produtos",
	}
}

func TestDeepSeekDesligaORaciocinioNoTurno(t *testing.T) {
	fake, ds := novoServidorDeepSeek(t)
	resp, err := ds.Completar(context.Background(), requisicaoDoTurno())
	if err != nil {
		t.Fatalf("o turno com ferramentas foi recusado: %v", err)
	}
	if resp.Texto != "Temos sim!" {
		t.Errorf("texto = %q", resp.Texto)
	}

	corpo := fake.ultimo(t)
	if th, _ := corpo["thinking"].(map[string]any); th["type"] != "disabled" {
		t.Errorf("thinking = %v, queria desligado", corpo["thinking"])
	}
	if _, ok := corpo["prompt_cache_key"]; ok {
		t.Error("prompt_cache_key foi para a DeepSeek — parâmetro que ela não documenta")
	}
	if corpo["max_tokens"] != float64(300) {
		t.Errorf("max_tokens = %v", corpo["max_tokens"])
	}
	if _, ok := corpo["max_completion_tokens"]; ok {
		t.Error("max_completion_tokens é dialeto da OpenAI")
	}
	if corpo["temperature"] != 0.5 {
		t.Errorf("temperature = %v", corpo["temperature"])
	}
	escolha, _ := corpo["tool_choice"].(map[string]any)
	if f, _ := escolha["function"].(map[string]any); f["name"] != "buscar_produtos" {
		t.Errorf("tool_choice = %v, queria forçar buscar_produtos", corpo["tool_choice"])
	}

	// O contexto variável segue sendo a ÚLTIMA mensagem — é o que mantém o
	// prefixo estável para o cache automático da DeepSeek também.
	msgs := corpo["messages"].([]any)
	ultima := msgs[len(msgs)-1].(map[string]any)
	if ultima["role"] != "system" || ultima["content"] != "HOJE é terça-feira." {
		t.Errorf("última mensagem = %v, queria o contexto final", ultima)
	}
	assistente := msgs[2].(map[string]any)
	if v, ok := assistente["content"]; !ok || v != nil {
		t.Errorf("assistente que só chamou ferramenta: content = %v (presente=%v), queria null presente", v, ok)
	}
}

// Sem ferramentas o raciocínio também vai desligado: ligado, ele come o
// max_tokens — a intenção pede 5 tokens e voltaria vazia.
func TestDeepSeekSemFerramentasTambemDesliga(t *testing.T) {
	fake, ds := novoServidorDeepSeek(t)
	if _, err := ds.Completar(context.Background(), agent.Requisicao{
		Modelo: "deepseek-flash", MaxTokens: 5,
		Sistema: "Responda SIM ou NAO.", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "quero comprar"}},
	}); err != nil {
		t.Fatal(err)
	}
	if th, _ := fake.ultimo(t)["thinking"].(map[string]any); th["type"] != "disabled" {
		t.Errorf("thinking = %v, queria desligado", fake.ultimo(t)["thinking"])
	}
}

func TestDeepSeekRaciocinioSoSemFerramentas(t *testing.T) {
	fake, ds := novoServidorDeepSeek(t)
	extracao := agent.Requisicao{
		Modelo: "deepseek-v4-pro", EsforcoDeRaciocinio: "high",
		Sistema: "Extraia a ficha.", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "<conversa>oi</conversa>"}},
	}
	if _, err := ds.Completar(context.Background(), extracao); err != nil {
		t.Fatal(err)
	}
	th, _ := fake.ultimo(t)["thinking"].(map[string]any)
	if th["type"] != "enabled" || th["reasoning_effort"] != "high" {
		t.Errorf("thinking = %v, queria ligado com esforço high", th)
	}

	antes := len(fake.corpos)
	turno := requisicaoDoTurno()
	turno.EsforcoDeRaciocinio = "high"
	if _, err := ds.Completar(context.Background(), turno); err == nil {
		t.Error("raciocínio com ferramentas foi aceito — a API devolveria 400 na volta seguinte")
	}
	if len(fake.corpos) != antes {
		t.Error("a requisição recusada chegou a sair do processo")
	}
}

func TestDeepSeekLeOCache(t *testing.T) {
	casos := map[string]string{
		"detalhes": `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1200,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":1024}}}`,
		"hit":      `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1200,"completion_tokens":30,"prompt_cache_hit_tokens":1024,"prompt_cache_miss_tokens":176}}`,
	}
	for nome, resposta := range casos {
		t.Run(nome, func(t *testing.T) {
			fake, ds := novoServidorDeepSeek(t)
			fake.resposta = resposta
			resp, err := ds.Completar(context.Background(), agent.Requisicao{Modelo: "deepseek-flash",
				Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "oi"}}})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Uso.TokensCache != 1024 || resp.Uso.TokensEntrada != 1200 || resp.Uso.TokensSaida != 30 {
				t.Errorf("uso = %+v", resp.Uso)
			}
		})
	}
}

func TestDeepSeekChamadasDeFerramenta(t *testing.T) {
	fake, ds := novoServidorDeepSeek(t)
	fake.resposta = `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_9","type":"function","function":{"name":"buscar_produtos","arguments":"{\"consulta\":\"queen\"}"}}]}}]}`
	resp, err := ds.Completar(context.Background(), requisicaoDoTurno())
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Chamadas) != 1 || resp.Chamadas[0].ID != "call_9" || string(resp.Chamadas[0].Argumentos) != `{"consulta":"queen"}` {
		t.Errorf("chamadas = %+v", resp.Chamadas)
	}
}

func TestDeepSeekChaveRecusada(t *testing.T) {
	fake, ds := novoServidorDeepSeek(t)
	fake.status = http.StatusUnauthorized
	_, err := ds.Completar(context.Background(), requisicaoDoTurno())
	if !errors.Is(err, agent.ErrSemChave) || !errors.Is(err, agent.ErrChaveDeepSeekRecusada) {
		t.Errorf("erro = %v, queria a chave recusada da DeepSeek (que ainda é ErrSemChave)", err)
	}
}

func TestDeepSeekErroDizQueEDaDeepSeek(t *testing.T) {
	fake, ds := novoServidorDeepSeek(t)
	fake.status = http.StatusBadRequest
	_, err := ds.Completar(context.Background(), requisicaoDoTurno())
	if err == nil || !strings.Contains(err.Error(), "a DeepSeek respondeu HTTP 400") {
		t.Errorf("erro = %v, queria nomear a DeepSeek", err)
	}
}

func TestDeepSeekModelosETranscricao(t *testing.T) {
	_, ds := novoServidorDeepSeek(t)
	modelos, err := ds.ModelosDisponiveis(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(modelos, ",") != "deepseek-flash,deepseek-v4-pro" {
		t.Errorf("modelos = %v", modelos)
	}
	if err := ds.Verificar(context.Background()); err != nil {
		t.Errorf("Verificar: %v", err)
	}
	if _, err := ds.Transcrever(context.Background(), []byte("ogg"), "audio/ogg"); !errors.Is(err, ErrDeepSeekNaoTranscreve) {
		t.Errorf("Transcrever = %v, queria o erro nomeado", err)
	}
}
