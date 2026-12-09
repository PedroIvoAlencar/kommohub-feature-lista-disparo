package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// servidorLiteLLM recusa o que o LiteLLM sem drop_params recusaria e guarda o
// último corpo recebido. O reasoning_effort passa quando vem liberado em
// allowed_openai_params, como no LiteLLM de verdade.
func servidorLiteLLM(t *testing.T, conteudo string) (*httptest.Server, *map[string]any) {
	srv, ultimo, _ := servidorLiteLLMCom(t, conteudo, true)
	return srv, ultimo
}

// servidorLiteLLMCom é o servidorLiteLLM que pode recusar o reasoning_effort
// mesmo liberado (LiteLLM antigo) e conta os pedidos de conversa. O modelo
// "quebrado" responde 400 a qualquer corpo — um pedido ruim de verdade.
func servidorLiteLLMCom(t *testing.T, conteudo string, aceitaDesligarPensamento bool) (*httptest.Server, *map[string]any, *int) {
	t.Helper()
	var ultimo map[string]any
	pedidos := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer chave-virtual" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3.6-35b"},{"id":"qwen-rapido"},{"id":"bge-embedding"},{"id":"whisper-1"}]}`)
		case "/v1/chat/completions":
			pedidos++
			corpo, _ := io.ReadAll(r.Body)
			ultimo = map[string]any{}
			_ = json.Unmarshal(corpo, &ultimo)
			if ultimo["model"] == "quebrado" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"message":"model not found"}}`)
				return
			}
			liberados, _ := ultimo["allowed_openai_params"].([]any)
			for _, proibido := range []string{"prompt_cache_key", "reasoning_effort", "max_completion_tokens", "thinking"} {
				if proibido == "reasoning_effort" && aceitaDesligarPensamento && slices.Contains(liberados, any("reasoning_effort")) {
					continue
				}
				if _, ok := ultimo[proibido]; ok {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"message":"unsupported param `+proibido+`"}}`)
					return
				}
			}
			for _, m := range ultimo["messages"].([]any) {
				if _, ok := m.(map[string]any)["content"]; !ok {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"message":"message without content"}}`)
					return
				}
			}
			resp := map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"content": conteudo}}},
				"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 3},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &ultimo, &pedidos
}

func TestHermesMandaOCorpoMinimoETiraOPensamento(t *testing.T) {
	srv, ultimo := servidorLiteLLM(t, "<think>o lead quer saber o preço</think>\n\nO colchão sai por R$ 1.299.")
	h := NovoHermes("chave-virtual", srv.URL+"/v1")
	r, err := h.Completar(context.Background(), agent.Requisicao{
		Modelo: "hermes/qwen3.6-35b", Temperatura: 0.4, MaxTokens: 300, ChaveDeCache: "conta-1",
		EsforcoDeRaciocinio: "low", Sistema: "Você atende.",
		Historico: []agent.Fala{
			{Papel: agent.PapelLead, Texto: "Quanto custa?"},
			{Papel: agent.PapelAgente, Chamadas: []agent.Chamada{{ID: "c1", Ferramenta: "buscar_produtos", Argumentos: []byte(`{}`)}}},
			{Papel: agent.PapelFerramenta, ChamadaID: "c1", Texto: "R$ 1.299"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Texto != "O colchão sai por R$ 1.299." {
		t.Errorf("texto = %q", r.Texto)
	}
	if (*ultimo)["model"] != "qwen3.6-35b" || (*ultimo)["max_tokens"] != float64(300) {
		t.Errorf("corpo = %v", *ultimo)
	}
	if (*ultimo)["reasoning_effort"] != "none" {
		t.Errorf("o pensamento tem de ir desligado: corpo = %v", *ultimo)
	}
	// A amostragem da Qwen para o modo sem pensamento; sem ela o modelo
	// quantizado entra em laço até o teto.
	if (*ultimo)["presence_penalty"] != 1.5 || (*ultimo)["top_p"] != 0.8 || (*ultimo)["temperature"] != 0.4 {
		t.Errorf("amostragem: corpo = %v", *ultimo)
	}
	if r.Uso.Modelo != "hermes/qwen3.6-35b" || r.Uso.TokensEntrada != 10 {
		t.Errorf("uso = %+v", r.Uso)
	}
}

func TestHermesSemTetoDaContaMandaOPadrao(t *testing.T) {
	// Teto 0 na conta é "sem limite" para a OpenAI. No LocalAI, sem limite o
	// modelo gera até encher o contexto, com a GPU parada para todo mundo.
	srv, ultimo := servidorLiteLLM(t, "Oi!")
	_, err := NovoHermes("chave-virtual", srv.URL+"/v1").Completar(context.Background(), agent.Requisicao{
		Modelo: "hermes/qwen3.6-35b", Sistema: "Você atende.",
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "Oi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if (*ultimo)["max_tokens"] != float64(tetoPadraoHermes) {
		t.Errorf("max_tokens = %v, quero %d", (*ultimo)["max_tokens"], tetoPadraoHermes)
	}
}

func TestHermesServidorQueRecusaDesligarOPensamento(t *testing.T) {
	srv, ultimo, pedidos := servidorLiteLLMCom(t, "Oi!", false)
	h := NovoHermes("chave-virtual", srv.URL+"/v1")
	req := agent.Requisicao{
		Modelo: "hermes/qwen3.6-35b", Sistema: "Você atende.",
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "Oi"}},
	}

	r, err := h.Completar(context.Background(), req)
	if err != nil || r.Texto != "Oi!" {
		t.Fatalf("o 400 do parâmetro tem de virar um segundo pedido sem ele: texto=%q err=%v", r.Texto, err)
	}
	if *pedidos != 2 {
		t.Errorf("pedidos = %d, quero 2 (o recusado e o refeito)", *pedidos)
	}

	// A instalação fica marcada: o próximo cliente já vai sem o parâmetro.
	if _, err := NovoHermes("chave-virtual", srv.URL+"/v1").Completar(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if *pedidos != 3 {
		t.Errorf("pedidos = %d, quero 3: depois da recusa não se paga o 400 de novo", *pedidos)
	}
	if _, ok := (*ultimo)["reasoning_effort"]; ok {
		t.Errorf("corpo = %v", *ultimo)
	}
}

func TestHermesPedidoRuimNaoMarcaAInstalacao(t *testing.T) {
	// Um 400 que se repete sem o parâmetro era do pedido, não do parâmetro: a
	// instalação continua desligando o pensamento.
	srv, ultimo, _ := servidorLiteLLMCom(t, "Oi!", true)
	h := NovoHermes("chave-virtual", srv.URL+"/v1")
	_, err := h.Completar(context.Background(), agent.Requisicao{
		Modelo: "hermes/quebrado", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "Oi"}},
	})
	if err == nil || !strings.Contains(err.Error(), "o Hermes respondeu HTTP 400") {
		t.Fatalf("err = %v", err)
	}
	if _, err := h.Completar(context.Background(), agent.Requisicao{
		Modelo: "hermes/qwen3.6-35b", Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "Oi"}},
	}); err != nil {
		t.Fatal(err)
	}
	if (*ultimo)["reasoning_effort"] != "none" {
		t.Errorf("corpo = %v", *ultimo)
	}
}

func TestHermesRespostaCortadaNoTetoNaoViraTexto(t *testing.T) {
	// 27/10: um lead da Sonhar recebeu 1024 tokens cortados no meio. Os dois
	// jeitos de o servidor dizer que cortou: finish_reason "length", ou "stop"
	// com o uso batendo no teto.
	casos := []struct {
		nome, fim string
		tokens    int
	}{
		{"finish_reason length", "length", 120},
		{"uso no teto com stop", "stop", 200},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{"finish_reason": c.fim,
						"message": map[string]any{"content": "Okay, the user is asking about the mattress. Let me check the"}}},
					"usage": map[string]any{"prompt_tokens": 9000, "completion_tokens": c.tokens},
				})
			}))
			t.Cleanup(srv.Close)
			r, err := NovoHermes("chave-virtual", srv.URL+"/v1").Completar(context.Background(), agent.Requisicao{
				Modelo: "hermes/qwen3.6-35b", MaxTokens: 200,
				Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "Oi"}},
			})
			if err == nil || !strings.Contains(err.Error(), "teto de 200 tokens") {
				t.Fatalf("err = %v; resposta cortada tem de virar erro", err)
			}
			if r.Texto != "" {
				t.Errorf("texto = %q; nada da resposta cortada pode chegar ao lead", r.Texto)
			}
		})
	}
}

func TestHermesCorteDizAFormaSemOConteudo(t *testing.T) {
	// O log do corte tem de separar laço de pensamento sem mostrar a conversa.
	laco := strings.Repeat("Temos o colchão Sonhar Plus em promoção hoje, quer ver? ", 30)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"finish_reason": "length",
				"message": map[string]any{"content": laco, "reasoning_content": "pensei"}}},
			"usage": map[string]any{"completion_tokens": 200},
		})
	}))
	t.Cleanup(srv.Close)
	_, err := NovoHermes("chave-virtual", srv.URL+"/v1").Completar(context.Background(), agent.Requisicao{
		Modelo: "hermes/qwen3.6-35b", MaxTokens: 200,
		Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "Oi"}},
	})
	if err == nil {
		t.Fatal("resposta cortada tem de virar erro")
	}
	for _, quero := range []string{"um trecho se repete 30 vezes", "6 de raciocínio à parte"} {
		if !strings.Contains(err.Error(), quero) {
			t.Errorf("err = %v; falta %q", err, quero)
		}
	}
	if strings.Contains(err.Error(), "colchão") {
		t.Errorf("o conteúdo da conversa não pode ir para o log: %v", err)
	}
}

func TestFormaDoCorte(t *testing.T) {
	casos := []struct{ texto, quero string }{
		{"Okay, the user wants the price. Let me check the catalog and the stock before the reply", "texto em inglês"},
		{"pensando no lead</think>Claro", "pensamento no texto"},
		{`<tool_call>{"name":"buscar_produtos"`, "chamada de ferramenta escrita no texto"},
	}
	for _, c := range casos {
		if got := formaDoCorte(c.texto, "", 0); !strings.Contains(got, c.quero) {
			t.Errorf("formaDoCorte(%q) = %q; falta %q", c.texto, got, c.quero)
		}
	}
	if got := formaDoCorte("Oi! Temos sim, o queen sai por R$ 1.299 à vista.", "", 0); strings.Contains(got, "repete") || strings.Contains(got, "inglês") {
		t.Errorf("resposta normal não é laço nem inglês: %q", got)
	}
}

func TestSemPensamentoQueNuncaFecha(t *testing.T) {
	if got := semPensamento("Claro!<think>o lead quer saber se tem queen, preciso ver"); got != "Claro!" {
		t.Errorf("semPensamento = %q", got)
	}
	if got := semPensamento("<think>raciocínio inteiro, cortado"); got != "" {
		t.Errorf("semPensamento = %q", got)
	}
}

func TestSemPensamentoComFechamentoSozinho(t *testing.T) {
	// O chat template que já abre o <think> manda só o fechamento.
	if got := semPensamento("pensando no lead...</think>Pode ser amanhã às 10h?"); got != "Pode ser amanhã às 10h?" {
		t.Errorf("semPensamento = %q", got)
	}
	if got := semPensamento("Sem raciocínio nenhum."); got != "Sem raciocínio nenhum." {
		t.Errorf("semPensamento = %q", got)
	}
}

func TestHermesListaSoOsModelosDeConversaComPrefixo(t *testing.T) {
	srv, _ := servidorLiteLLM(t, "")
	modelos, err := NovoHermes("chave-virtual", srv.URL+"/v1").ModelosDisponiveis(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(modelos, []string{"hermes/qwen3.6-35b", "hermes/qwen-rapido"}) {
		t.Errorf("modelos = %v", modelos)
	}
	for _, m := range modelos {
		if agent.ProvedorDoModelo(m) != agent.ProvedorHermes {
			t.Errorf("%s não é do Hermes para o domínio", m)
		}
	}
}

func TestHermesChaveRecusada(t *testing.T) {
	srv, _ := servidorLiteLLM(t, "")
	err := NovoHermes("outra", srv.URL+"/v1").Verificar(context.Background())
	if !errors.Is(err, agent.ErrSemChave) || !strings.Contains(err.Error(), "Hermes") {
		t.Errorf("err = %v", err)
	}
	if FabricaHermes("") != nil {
		t.Error("sem HERMES_BASE_URL a fábrica tem de ser nula (é o que esconde o card)")
	}
}
