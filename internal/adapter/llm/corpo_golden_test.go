package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// A trava de "conta na OpenAI não muda um byte".
//
// A DeepSeek entrou como segundo provedor reaproveitando o transporte e a
// tradução de mensagens deste pacote. O risco de dividir código é o parâmetro
// de um vazar para o outro — um "thinking" que a OpenAI recusa, um
// prompt_cache_key que some e derruba o cache de toda conta. Estes corpos são
// os que a OpenAI recebia ANTES da DeepSeek existir, byte a byte: qualquer
// diferença aqui é mudança de comportamento para cliente que não pediu nada.
//
// json.Marshal de map ordena as chaves, então a comparação exata é estável.

type casoGolden struct {
	nome     string
	req      agent.Requisicao
	esperado string
}

func casosDoGolden() []casoGolden {
	ferramentas := []agent.Ferramenta{
		{Nome: "buscar_produtos", Descricao: "Consulta o catálogo.", Schema: json.RawMessage(`{"type":"object","properties":{"consulta":{"type":"string"}}}`)},
		{Nome: "mover_card", Descricao: "Move o lead de etapa.", Schema: json.RawMessage(`{"type":"object"}`)},
	}
	historico := []agent.Fala{
		{Papel: agent.PapelLead, Texto: "tem colchão queen?"},
		{Papel: agent.PapelAgente, Chamadas: []agent.Chamada{{ID: "call_1", Ferramenta: "buscar_produtos", Argumentos: json.RawMessage(`{"consulta":"queen"}`)}}},
		{Papel: agent.PapelFerramenta, ChamadaID: "call_1", Texto: `{"results":[]}`},
	}
	return []casoGolden{
		{
			nome: "simples",
			req: agent.Requisicao{
				Modelo: "gpt-4o-mini", Temperatura: 0.7,
				Sistema:   "Você atende a loja.",
				Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "oi"}},
			},
			esperado: `{"messages":[{"role":"system","content":"Você atende a loja."},{"role":"user","content":"oi"}],"model":"gpt-4o-mini","temperature":0.7}`,
		},
		{
			nome: "turno completo",
			req: agent.Requisicao{
				Modelo: "gpt-4o-mini", Temperatura: 0.5,
				Sistema:               "Você atende a loja.",
				Historico:             historico,
				Ferramentas:           ferramentas,
				ContextoFinal:         "HOJE é segunda-feira.",
				ChaveDeCache:          "conta-abc",
				FerramentaObrigatoria: "buscar_produtos",
				MaxTokens:             300,
			},
			esperado: `{"max_tokens":300,"messages":[{"role":"system","content":"Você atende a loja."},{"role":"user","content":"tem colchão queen?"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"buscar_produtos","arguments":"{\"consulta\":\"queen\"}"}}]},{"role":"tool","content":"{\"results\":[]}","tool_call_id":"call_1"},{"role":"system","content":"HOJE é segunda-feira."}],"model":"gpt-4o-mini","prompt_cache_key":"conta-abc","temperature":0.5,"tool_choice":{"function":{"name":"buscar_produtos"},"type":"function"},"tools":[{"function":{"description":"Consulta o catálogo.","name":"buscar_produtos","parameters":{"type":"object","properties":{"consulta":{"type":"string"}}}},"type":"function"},{"function":{"description":"Move o lead de etapa.","name":"mover_card","parameters":{"type":"object"}},"type":"function"}]}`,
		},
		{
			nome: "série o com teto",
			req: agent.Requisicao{
				Modelo: "o4-mini", Temperatura: 0.7, MaxTokens: 500,
				Sistema:   "Você atende a loja.",
				Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "oi"}},
			},
			esperado: `{"max_completion_tokens":500,"messages":[{"role":"system","content":"Você atende a loja."},{"role":"user","content":"oi"}],"model":"o4-mini"}`,
		},
		{
			nome: "gpt-4o com teto",
			req: agent.Requisicao{
				Modelo: "gpt-4o", Temperatura: 0, MaxTokens: 600,
				Sistema:   "Extraia a ficha.",
				Historico: []agent.Fala{{Papel: agent.PapelLead, Texto: "<conversa>oi</conversa>"}},
			},
			esperado: `{"max_tokens":600,"messages":[{"role":"system","content":"Extraia a ficha."},{"role":"user","content":"\u003cconversa\u003eoi\u003c/conversa\u003e"}],"model":"gpt-4o","temperature":0}`,
		},
	}
}

func TestCorpoDaOpenAINaoMuda(t *testing.T) {
	for _, c := range casosDoGolden() {
		t.Run(c.nome, func(t *testing.T) {
			var corpo []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				corpo, _ = io.ReadAll(r.Body)
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
			}))
			defer srv.Close()

			if _, err := NovoOpenAI("k", srv.URL).Completar(context.Background(), c.req); err != nil {
				t.Fatalf("Completar: %v", err)
			}
			if string(corpo) != c.esperado {
				t.Errorf("o corpo mandado à OpenAI mudou:\n  veio:     %s\n  esperado: %s", corpo, c.esperado)
			}
		})
	}
}
