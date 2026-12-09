package handlers

import (
	"encoding/json"
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
)

// TestFerramentasDoAgente_MergeComCatalogo trava a semântica do registry: o
// catálogo manda no rótulo, na descrição de fábrica e no writes; o jsonb do v1
// só sobrepõe ligado/desligado e descrição customizada. Sem isso, "restaurar o
// padrão" devolvia o próprio texto editado.
func TestFerramentasDoAgente_MergeComCatalogo(t *testing.T) {
	// jsonb vazio → catálogo inteiro, tudo de fábrica.
	todas := ferramentasDoAgente(nil)
	if len(todas) != len(catalogoDeFerramentas()) {
		t.Fatalf("catálogo = %d ferramentas, veio %d", len(catalogoDeFerramentas()), len(todas))
	}

	// v1 guardou mover_card desligada e com descrição customizada.
	raw := json.RawMessage(`[{"name":"mover_card","enabled":false,"description":"só mova quando o lead pedir orçamento","writes":true}]`)
	fs := ferramentasDoAgente(raw)

	var mover *gen.AgentTool
	for i := range fs {
		if fs[i].Name == "mover_card" {
			mover = &fs[i]
		}
	}
	if mover == nil {
		t.Fatal("mover_card sumiu do merge")
	}
	if mover.Enabled {
		t.Error("mover_card devia estar desligada (estado guardado)")
	}
	if mover.Description != "só mova quando o lead pedir orçamento" {
		t.Errorf("descrição customizada não valeu: %q", mover.Description)
	}
	if mover.DefaultDescription == mover.Description {
		t.Error("default_description devia ser a de fábrica, não a customizada")
	}
	if mover.Label != "Mover card" {
		t.Errorf("rótulo do catálogo não valeu: %q", mover.Label)
	}

	// As demais do catálogo continuam presentes mesmo sem estar no jsonb.
	if len(fs) != len(catalogoDeFerramentas()) {
		t.Fatalf("merge devia manter o catálogo inteiro: %d vs %d", len(fs), len(catalogoDeFerramentas()))
	}

	// Ferramenta desconhecida do v1 não some.
	raw = json.RawMessage(`[{"name":"tool_legada","label":"Legada","description":"faz algo do v1","enabled":true}]`)
	fs = ferramentasDoAgente(raw)
	achou := false
	for _, f := range fs {
		if f.Name == "tool_legada" {
			achou = true
		}
	}
	if !achou {
		t.Error("ferramenta legada do v1 sumiu")
	}
}

// Salvar qualquer ajuste de ferramenta congela no jsonb a descrição de fábrica
// do dia — duas contas da produção seguiam com a ordem antiga de mandar o link
// junto, depois de corrigida. Padrão antigo guardado vale como "não mexeu";
// texto do operador continua mandando, e o ligado/desligado guardado também.
func TestDescricaoDeFabricaAntigaNaoPrendeAConta(t *testing.T) {
	var atual string
	for _, f := range catalogoDeFerramentas() {
		if f.Name == "buscar_produtos" {
			atual = f.Description
		}
	}
	for i, antiga := range descricoesDeFabricaAnteriores["buscar_produtos"] {
		if antiga == atual {
			t.Fatalf("o padrão de hoje está na lista dos antigos (%d)", i)
		}
		salvo, _ := json.Marshal([]map[string]any{{"name": "buscar_produtos", "enabled": false, "description": antiga}})
		f := buscarNoMerge(t, ferramentasDoAgente(salvo), "buscar_produtos")
		if f.Description != atual {
			t.Errorf("padrão antigo %d congelado no jsonb continuou valendo: %q", i, f.Description)
		}
		if f.Enabled {
			t.Errorf("o desligado guardado junto com o padrão antigo %d se perdeu", i)
		}
	}

	proprio := "Consulte o catálogo antes de falar de preço. Mande o link sempre."
	salvo, _ := json.Marshal([]map[string]any{{"name": "buscar_produtos", "description": proprio}})
	if f := buscarNoMerge(t, ferramentasDoAgente(salvo), "buscar_produtos"); f.Description != proprio {
		t.Errorf("texto escrito pelo operador foi trocado pelo padrão: %q", f.Description)
	}
}

func buscarNoMerge(t *testing.T, fs []gen.AgentTool, nome string) gen.AgentTool {
	t.Helper()
	for _, f := range fs {
		if f.Name == nome {
			return f
		}
	}
	t.Fatalf("%s sumiu do merge", nome)
	return gen.AgentTool{}
}
