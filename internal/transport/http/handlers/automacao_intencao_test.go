package handlers

import (
	"testing"

	"github.com/agenciabs7/kommohub/api/gen"
)

func condIntencao(valor string, op gen.ConditionOperator) gen.AutomationCondition {
	return gen.AutomationCondition{Field: gen.ConditionFieldIntencao, Operator: op, Value: &valor}
}

// TestIntencaoNaoClassificadaNaoCasaComNada: é a regra que impede o pior caso.
//
// Sem chave da OpenAI, ou com a API fora do ar, a intenção não é classificada.
// Se "não classificada" valesse como "não expressa", uma regra de `ne` — "avise
// quando NÃO for fechamento" — dispararia em toda mensagem que chega, na conta
// inteira, justamente quando a IA está indisponível.
func TestIntencaoNaoClassificadaNaoCasaComNada(t *testing.T) {
	semVeredito := contextoAutomacao{Mensagem: "vou levar esse mesmo"}
	for _, op := range []gen.ConditionOperator{gen.Eq, gen.Ne} {
		if comparaIntencao(semVeredito, condIntencao("fechamento de venda", op)) {
			t.Errorf("operador %s casou sem classificação; não saber não é saber que não", op)
		}
	}
}

// TestIntencaoCasaPeloVeredito: eq casa quando expressa, ne quando não expressa.
func TestIntencaoCasaPeloVeredito(t *testing.T) {
	ctx := contextoAutomacao{
		Mensagem:  "pode faturar, vou levar",
		Intencoes: map[string]bool{"fechamento de venda": true, "reclamação": false},
	}
	casos := []struct {
		intencao string
		op       gen.ConditionOperator
		querido  bool
	}{
		{"fechamento de venda", gen.Eq, true},
		{"fechamento de venda", gen.Ne, false},
		{"reclamação", gen.Eq, false},
		{"reclamação", gen.Ne, true},
	}
	for _, c := range casos {
		if got := comparaIntencao(ctx, condIntencao(c.intencao, c.op)); got != c.querido {
			t.Errorf("%q %s = %v, queria %v", c.intencao, c.op, got, c.querido)
		}
	}
}

// TestIntencaoIgnoraCaixaEEspaco: "Fechamento de Venda" na regra e
// "fechamento de venda" no cache precisam ser UMA classificação, não duas
// chamadas de IA por mensagem.
func TestIntencaoIgnoraCaixaEEspaco(t *testing.T) {
	ctx := contextoAutomacao{Intencoes: map[string]bool{"fechamento de venda": true}}
	if !comparaIntencao(ctx, condIntencao("  Fechamento de Venda  ", gen.Eq)) {
		t.Error("a normalização da chave não pegou caixa e espaço")
	}

	pedidas := intencoesPedidas([]gen.AutomationCondition{
		condIntencao("Fechamento de Venda", gen.Eq),
		condIntencao("fechamento de venda", gen.Ne),
		condIntencao("quer orçamento", gen.Eq),
	})
	if len(pedidas) != 2 {
		t.Errorf("intenções pedidas = %v, queria 2 (a repetida conta uma vez)", pedidas)
	}
}

// TestIntencaoSemValorNaoCasa: regra salva pela metade não vira alarme.
func TestIntencaoSemValorNaoCasa(t *testing.T) {
	ctx := contextoAutomacao{Intencoes: map[string]bool{"": true}}
	vazio := ""
	if comparaIntencao(ctx, gen.AutomationCondition{
		Field: gen.ConditionFieldIntencao, Operator: gen.Eq, Value: &vazio,
	}) {
		t.Error("condição sem intenção descrita não pode casar")
	}
	if comparaIntencao(ctx, gen.AutomationCondition{
		Field: gen.ConditionFieldIntencao, Operator: gen.Eq,
	}) {
		t.Error("condição sem value não pode casar")
	}
}

// TestIntencoesPendentesNaoRepetemChamada: a segunda regra que pergunta a mesma
// intenção não paga outra chamada de IA.
func TestIntencoesPendentesNaoRepetemChamada(t *testing.T) {
	jaFeitas := map[string]bool{"fechamento de venda": true}
	faltam := intencoesPendentes([]string{"fechamento de venda", "reclamação"}, jaFeitas)
	if len(faltam) != 1 || faltam[0] != "reclamação" {
		t.Errorf("pendentes = %v, queria só a reclamação", faltam)
	}
	if n := len(intencoesPendentes([]string{"fechamento de venda"}, jaFeitas)); n != 0 {
		t.Errorf("pendentes = %d, queria 0", n)
	}
}

// TestRespostaEhSim tolera o que os modelos acrescentam por conta própria.
func TestRespostaEhSim(t *testing.T) {
	sim := []string{"SIM", "sim", " Sim. ", "sim,", "**SIM**"}
	nao := []string{"NAO", "não", "nao.", "", "talvez", "Não, a mensagem não expressa isso"}
	for _, r := range sim {
		if !respostaEhSim(r) {
			t.Errorf("%q devia ser sim", r)
		}
	}
	for _, r := range nao {
		if respostaEhSim(r) {
			t.Errorf("%q NÃO devia ser sim", r)
		}
	}
}

// TestSomenteDigitosLimpaOTelefoneDigitado: o painel aceita máscara, o provedor
// quer dígitos. Recusar por causa do parêntese seria um alerta que nunca sai.
func TestSomenteDigitosLimpaOTelefoneDigitado(t *testing.T) {
	casos := map[string]string{
		"(83) 99942-3020":   "83999423020",
		"+55 83 99942-3020": "5583999423020",
		"83999423020":       "83999423020",
		"":                  "",
		"sem numero":        "",
	}
	for entrada, querido := range casos {
		if got := somenteDigitos(entrada); got != querido {
			t.Errorf("somenteDigitos(%q) = %q, queria %q", entrada, got, querido)
		}
	}
}
