package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

func TestCompletarComFerramentas(t *testing.T) {
	var enviado map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("caminho inesperado: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer chave-teste" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &enviado)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"choices":[{"message":{"content":"Movi o card.","tool_calls":[
				{"id":"call_1","type":"function","function":{"name":"mover_card","arguments":"{\"stage_id\":\"x\"}"}}
			]}}],
			"usage":{"prompt_tokens":12,"completion_tokens":8}
		}`)
	}))
	defer srv.Close()

	c := NovoOpenAI("chave-teste", srv.URL)
	resp, err := c.Completar(context.Background(), agent.Requisicao{
		Modelo:      "gpt-4o-mini",
		Sistema:     "Você é o atendente.",
		Historico:   []agent.Fala{{Papel: agent.PapelLead, Texto: "quero mudar de etapa"}},
		Ferramentas: []agent.Ferramenta{{Nome: "mover_card", Descricao: "move o card", Schema: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if resp.Texto != "Movi o card." {
		t.Errorf("texto = %q", resp.Texto)
	}
	if len(resp.Chamadas) != 1 || resp.Chamadas[0].Ferramenta != "mover_card" || resp.Chamadas[0].ID != "call_1" {
		t.Fatalf("chamadas = %+v", resp.Chamadas)
	}
	if string(resp.Chamadas[0].Argumentos) != `{"stage_id":"x"}` {
		t.Errorf("argumentos = %s", resp.Chamadas[0].Argumentos)
	}
	if resp.Uso.TokensEntrada != 12 || resp.Uso.TokensSaida != 8 || resp.Uso.Modelo != "gpt-4o-mini" {
		t.Errorf("uso = %+v", resp.Uso)
	}

	// A requisição levou as ferramentas e o system prompt na frente.
	if _, ok := enviado["tools"]; !ok {
		t.Error("a requisição não incluiu tools")
	}
	if msgs, ok := enviado["messages"].([]any); !ok || len(msgs) != 2 {
		t.Errorf("messages = %v, queria 2 (system + user)", enviado["messages"])
	}
	// Sem obrigação, tool_choice fica de fora — o modelo decide.
	if _, ok := enviado["tool_choice"]; ok {
		t.Error("tool_choice presente sem FerramentaObrigatoria")
	}
}

// A consulta obrigatória do catálogo depende disto: FerramentaObrigatoria vira
// o tool_choice que FORÇA o modelo a chamar a ferramenta — obrigação, não
// pedido de prompt.
func TestCompletarComFerramentaObrigatoria(t *testing.T) {
	var enviado map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &enviado)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":""}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer srv.Close()

	c := NovoOpenAI("chave-teste", srv.URL)
	_, err := c.Completar(context.Background(), agent.Requisicao{
		Modelo:                "gpt-4o-mini",
		Historico:             []agent.Fala{{Papel: agent.PapelLead, Texto: "tem casa em Betim?"}},
		Ferramentas:           []agent.Ferramenta{{Nome: "buscar_produtos", Descricao: "busca no catálogo"}},
		FerramentaObrigatoria: "buscar_produtos",
	})
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}

	tc, ok := enviado["tool_choice"].(map[string]any)
	if !ok {
		t.Fatalf("tool_choice = %v, queria o objeto de função forçada", enviado["tool_choice"])
	}
	fn, _ := tc["function"].(map[string]any)
	if tc["type"] != "function" || fn["name"] != "buscar_produtos" {
		t.Errorf("tool_choice = %v, queria function/buscar_produtos", tc)
	}
}

func TestVerificarMapeiaErro(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer ok.Close()
	if err := NovoOpenAI("k", ok.URL).Verificar(context.Background()); err != nil {
		t.Errorf("200 devia passar, veio %v", err)
	}

	negado := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer negado.Close()
	if err := NovoOpenAI("k", negado.URL).Verificar(context.Background()); !errors.Is(err, agent.ErrSemChave) {
		t.Errorf("401 devia virar ErrSemChave, veio %v", err)
	}
}

func TestModelosFiltraChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[
			{"id":"gpt-4o-mini"},{"id":"text-embedding-3-small"},{"id":"whisper-1"},{"id":"o3-mini"}
		]}`)
	}))
	defer srv.Close()

	ms, err := NovoOpenAI("k", srv.URL).ModelosDisponiveis(context.Background())
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(ms) != 2 {
		t.Fatalf("modelos = %v, queria só os de chat (gpt-4o-mini, o3-mini)", ms)
	}
}

// --- repetição de falha passageira (12/08) ---
//
// Um timeout perdia a reavaliação daquele lead até a passada seguinte, e num
// caso a mesma falha voltou cinco horas seguidas. Estes testes travam o que
// pode e o que NÃO pode ser repetido.

// TestRepeteFalhaPassageira: 500 na primeira, 200 na segunda — e o corpo tem de
// chegar inteiro na segunda, senão a API responde 400 como se o pedido fosse
// ruim (é a falha mais silenciosa da repetição).
func TestRepeteFalhaPassageira(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			viagens := 0
			var corpos []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				corpos = append(corpos, string(b))
				viagens++
				if viagens == 1 {
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"error":{"message":"tente de novo"}}`))
					return
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
			}))
			defer srv.Close()

			c := NovoOpenAI("k", srv.URL)
			resp, err := c.Completar(context.Background(), agent.Requisicao{
				Modelo: "gpt-4o", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "oi"}},
			})
			if err != nil {
				t.Fatalf("devia ter dado certo na segunda tentativa: %v", err)
			}
			if resp.Texto != "ok" {
				t.Errorf("texto = %q", resp.Texto)
			}
			if viagens != 2 {
				t.Errorf("viagens = %d, queria 2", viagens)
			}
			if len(corpos) != 2 || corpos[0] != corpos[1] {
				t.Errorf("o corpo não foi rebobinado:\n  1ª: %q\n  2ª: %q", corpos[0], corpos[1])
			}
			if corpos[1] == "" {
				t.Error("segunda viagem foi com corpo vazio")
			}
		})
	}
}

// TestNaoRepeteOQueVaiFalharIgual: 400 é pedido ruim e 401 é chave errada. Os
// dois se repetem idênticos, então insistir só queima cota e atrasa a fila.
func TestNaoRepeteOQueVaiFalharIgual(t *testing.T) {
	casos := []struct {
		status int
		querFn func(error) bool
	}{
		{http.StatusBadRequest, func(err error) bool { return err != nil }},
		{http.StatusUnauthorized, func(err error) bool { return errors.Is(err, agent.ErrSemChave) }},
		{http.StatusForbidden, func(err error) bool { return errors.Is(err, agent.ErrSemChave) }},
	}
	for _, c := range casos {
		t.Run(http.StatusText(c.status), func(t *testing.T) {
			viagens := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				viagens++
				w.WriteHeader(c.status)
			}))
			defer srv.Close()

			_, err := NovoOpenAI("k", srv.URL).Completar(context.Background(), agent.Requisicao{Modelo: "gpt-4o"})
			if !c.querFn(err) {
				t.Errorf("erro inesperado: %v", err)
			}
			if viagens != 1 {
				t.Errorf("viagens = %d, queria 1 (não se repete)", viagens)
			}
		})
	}
}

// TestDesisteDepoisDeTresTentativas: falha passageira que não passa não pode
// prender a passada — três viagens e devolve o erro de verdade, não
// "context canceled".
func TestDesisteDepoisDeTresTentativas(t *testing.T) {
	viagens := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		viagens++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	_, err := NovoOpenAI("k", srv.URL).Completar(context.Background(), agent.Requisicao{Modelo: "gpt-4o"})
	if err == nil {
		t.Fatal("queria erro depois de esgotar as tentativas")
	}
	if viagens != tentativasOpenAI {
		t.Errorf("viagens = %d, queria %d", viagens, tentativasOpenAI)
	}
	if !strings.Contains(err.Error(), "503") {
		t.Errorf("o erro devolvido devia ser a causa real, veio: %v", err)
	}
}

// TestContextoMortoDevolveACausaReal: quem lê o histórico da regra amanhã precisa
// da causa, não do sintoma do cancelamento.
func TestContextoMortoDevolveACausaReal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ctx, cancelar := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelar()

	_, err := NovoOpenAI("k", srv.URL).Completar(ctx, agent.Requisicao{Modelo: "gpt-4o"})
	if err == nil {
		t.Fatal("queria erro")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("queria a causa real (HTTP 500), veio: %v", err)
	}
}

// TestRepeteFalhaDeTransporte: conexão que morre no meio é o caso real de 12/08
// (timeout do cliente). Aqui a primeira viagem tem a conexão derrubada sem
// resposta — mesmo efeito, sem esperar 90 segundos no teste.
func TestRepeteFalhaDeTransporte(t *testing.T) {
	viagens := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		viagens++
		if viagens == 1 {
			// Derruba a conexão sem escrever resposta: o cliente vê erro de
			// transporte, não status HTTP.
			if hj, ok := w.(http.Hijacker); ok {
				conexao, _, err := hj.Hijack()
				if err == nil {
					_ = conexao.Close()
					return
				}
			}
			t.Fatal("não consegui derrubar a conexão")
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"segunda deu certo"}}]}`))
	}))
	defer srv.Close()

	resp, err := NovoOpenAI("k", srv.URL).Completar(context.Background(), agent.Requisicao{
		Modelo: "gpt-4o", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "oi"}},
	})
	if err != nil {
		t.Fatalf("a segunda tentativa devia ter passado: %v", err)
	}
	if resp.Texto != "segunda deu certo" {
		t.Errorf("texto = %q", resp.Texto)
	}
	if viagens != 2 {
		t.Errorf("viagens = %d, queria 2", viagens)
	}
}

// A família gpt-5 aparecia no seletor (a lista ao vivo deixa "gpt-" passar) e
// tomava 400 em todo turno, porque recebia temperature. Agora fala o dialeto de
// raciocínio — e o esforço só vai quando alguém pede.
func TestGpt5FalaODialetoDeRaciocinio(t *testing.T) {
	var corpos []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &m)
		corpos = append(corpos, m)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	c := NovoOpenAI("k", srv.URL)
	base := agent.Requisicao{Modelo: "gpt-5.4-mini", Temperatura: 0.7, MaxTokens: 800,
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "oi"}}}
	if _, err := c.Completar(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	comEsforco := base
	comEsforco.EsforcoDeRaciocinio = "low"
	if _, err := c.Completar(context.Background(), comEsforco); err != nil {
		t.Fatal(err)
	}

	for i, corpo := range corpos {
		if _, ok := corpo["temperature"]; ok {
			t.Errorf("chamada %d: gpt-5 recebeu temperature — a OpenAI recusa com 400", i)
		}
		if _, ok := corpo["max_tokens"]; ok {
			t.Errorf("chamada %d: gpt-5 recebeu max_tokens em vez de max_completion_tokens", i)
		}
		if corpo["max_completion_tokens"] != float64(800) {
			t.Errorf("chamada %d: max_completion_tokens = %v", i, corpo["max_completion_tokens"])
		}
	}
	if _, ok := corpos[0]["reasoning_effort"]; ok {
		t.Error("reasoning_effort foi sem ninguém pedir — muda o comportamento de quem já usa o modelo")
	}
	if corpos[1]["reasoning_effort"] != "low" {
		t.Errorf("reasoning_effort = %v, queria low", corpos[1]["reasoning_effort"])
	}
}
