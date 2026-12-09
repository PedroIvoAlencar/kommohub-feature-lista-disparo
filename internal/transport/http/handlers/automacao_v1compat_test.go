package handlers

import (
	"encoding/json"
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
)

// As regras herdadas da v1 falam outro dialeto, e a diferença é silenciosa: sem
// "operator" o motor devolve false para toda mensagem, e a regra parece existir
// sem nunca rodar. Foi o que manteve quatro automações da agência com
// exec_total=0 desde sempre.

func TestCondicaoDaV1UsaOpNoLugarDeOperator(t *testing.T) {
	// Exatamente como está gravado em produção.
	bruto := []byte(`[{"op": "contains", "field": "mensagem", "value": "orçamento"}]`)

	conds := condicoesDaRegra(bruto)
	if len(conds) != 1 {
		t.Fatalf("condições = %d, queria 1", len(conds))
	}
	if conds[0].Operator != gen.Contains {
		t.Errorf("operator = %q, queria contains — sem isso a regra nunca casa", conds[0].Operator)
	}
	if conds[0].Field != gen.ConditionFieldMensagem {
		t.Errorf("field = %q", conds[0].Field)
	}

	// E a regra realmente passa a casar.
	if !avaliarCondicao(conds[0], contextoAutomacao{Mensagem: "segue o ORÇAMENTO do equipamento"}) {
		t.Error("a condição devia casar depois de normalizada")
	}
}

// TestFormatoNovoNaoEhAlterado: regra já no formato v2 não pode ser tocada.
func TestFormatoNovoNaoEhAlterado(t *testing.T) {
	bruto := []byte(`[{"field":"mensagem","operator":"eq","value":"oi"}]`)
	conds := condicoesDaRegra(bruto)
	if len(conds) != 1 || conds[0].Operator != gen.Eq {
		t.Fatalf("condição do formato novo veio errada: %+v", conds)
	}
}

// TestOperatorVenceOp: regra convertida pela metade (com os dois campos) manda
// no que o formato NOVO diz — senão a conversão nunca teria efeito.
func TestOperatorVenceOp(t *testing.T) {
	bruto := []byte(`[{"field":"mensagem","op":"contains","operator":"eq","value":"oi"}]`)
	conds := condicoesDaRegra(bruto)
	if len(conds) != 1 || conds[0].Operator != gen.Eq {
		t.Errorf("operator devia vencer op, veio %+v", conds)
	}
}

func TestCondicoesIlegiveisNaoDerrubam(t *testing.T) {
	// Regra corrompida não pode entrar em pânico nem virar condição fantasma:
	// lista vazia significa "sem filtro", então o chamador precisa receber nil.
	for _, ruim := range [][]byte{nil, []byte(""), []byte("{"), []byte(`{"nao":"e lista"}`)} {
		if c := condicoesDaRegra(ruim); c != nil {
			t.Errorf("entrada %q devia virar nil, veio %+v", ruim, c)
		}
	}
}

// TestNomeDaEtapaNaAcaoDaV1: a ação antiga guarda a etapa pelo nome.
func TestNomeDaEtapaNaAcaoDaV1(t *testing.T) {
	var ac gen.AutomationAction
	if err := json.Unmarshal(
		[]byte(`{"type":"mover_card","args":{"etapa_destino":" Orçamento informado "}}`), &ac); err != nil {
		t.Fatalf("ação da v1 ilegível: %v", err)
	}
	if nome := nomeDeEtapaV1(ac); nome != "Orçamento informado" {
		t.Errorf("nome = %q (devia vir aparado)", nome)
	}

	// Ação no formato novo não tem nome nenhum para pescar.
	var nova gen.AutomationAction
	_ = json.Unmarshal([]byte(`{"type":"mover_card","stage_id":"`+
		"00000000-0000-0000-0000-000000000001"+`"}`), &nova)
	if nome := nomeDeEtapaV1(nova); nome != "" {
		t.Errorf("ação nova não devia ter etapa_destino, veio %q", nome)
	}
}
