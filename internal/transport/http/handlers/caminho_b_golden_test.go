package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// O caminho de chat direto — resumo, auditoria, digest, intenção e playground
// falam com a OpenAI por aqui, sem o adapter. É a outra metade de "conta na
// OpenAI não muda um byte" (a primeira é o golden do adapter, em
// internal/adapter/llm): a DeepSeek entrou ao lado deste caminho, e o corpo
// que a OpenAI recebe precisa continuar o de antes.

func TestCorpoDoChatDiretoNaoMuda(t *testing.T) {
	casos := []struct {
		nome        string
		modelo      string
		temperatura float64
		maxTokens   int
		esperado    string
	}{
		{"intenção", "gpt-4o-mini", 0.3, 5,
			`{"max_tokens":5,"messages":[{"role":"system","content":"Responda SIM ou NAO."},{"role":"user","content":"quero comprar"}],"model":"gpt-4o-mini","temperature":0.3}`},
		{"playground sem teto", "gpt-4o", 0.7, 0,
			`{"messages":[{"role":"system","content":"Responda SIM ou NAO."},{"role":"user","content":"quero comprar"}],"model":"gpt-4o","temperature":0.7}`},
		{"série o", "o3-mini", 0.7, 600,
			`{"max_completion_tokens":600,"messages":[{"role":"system","content":"Responda SIM ou NAO."},{"role":"user","content":"quero comprar"}],"model":"o3-mini"}`},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			var corpo []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				corpo, _ = io.ReadAll(r.Body)
				responderJSON(w, http.StatusOK, map[string]any{
					"choices": []any{map[string]any{"message": map[string]any{"content": "SIM"}}},
				})
			}))
			defer srv.Close()

			_, err := chamarChatOpenAI(context.Background(), srv.URL, "k", c.modelo, c.temperatura, c.maxTokens, []chatMsg{
				{Role: "system", Content: "Responda SIM ou NAO."},
				{Role: "user", Content: "quero comprar"},
			})
			if err != nil {
				t.Fatalf("chamarChatOpenAI: %v", err)
			}
			if string(corpo) != c.esperado {
				t.Errorf("o corpo do chat direto mudou:\n  veio:     %s\n  esperado: %s", corpo, c.esperado)
			}
		})
	}
}

// pedirTexto é a porta dos jobs (resumo, auditoria, digest) e da intenção. O
// que ele manda à OpenAI de uma conta que não escolheu outro provedor é este
// corpo, exatamente.
func TestPedirTextoNaOpenAINaoMuda(t *testing.T) {
	s := novaSuite(t, comIA("SIM"))
	rota := rotaIA{Provedor: agent.ProvedorOpenAI, Modelo: "gpt-4o-mini", Chave: "sk-de-teste"}
	if _, err := s.Srv.pedirTexto(context.Background(), rota,
		"Responda SIM ou NAO.", "quero comprar", 5, "intencao"); err != nil {
		t.Fatalf("pedirTexto: %v", err)
	}
	pedido := s.OpenAI.UmaEm(t, "/chat/completions")
	const esperado = `{"max_tokens":5,"messages":[{"role":"system","content":"Responda SIM ou NAO."},{"role":"user","content":"quero comprar"}],"model":"gpt-4o-mini","temperature":0.3}`
	if string(pedido.Corpo) != esperado {
		t.Errorf("o corpo do pedirTexto mudou:\n  veio:     %s\n  esperado: %s", pedido.Corpo, esperado)
	}
	if pedido.Token != "Bearer sk-de-teste" {
		t.Errorf("Authorization = %q", pedido.Token)
	}
}
