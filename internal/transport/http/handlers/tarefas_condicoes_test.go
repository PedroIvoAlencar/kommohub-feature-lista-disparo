package handlers

import (
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Condições de tarefa do Kommo.
//
// O caso que exige cuidado não é a tarefa vencida — é o card SEM tarefa. Uma
// comparação numérica sobre o que não existe não pode virar verdadeira, senão
// "vence em menos de 2 horas" dispara em todo card sem tarefa nenhuma.

var agoraDoTeste = time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)

func ctxComTarefas(ts ...account.Tarefa) contextoAutomacao {
	return contextoAutomacao{TarefasAbertas: ts, Agora: agoraDoTeste}
}

func cond(campo gen.ConditionField, op gen.ConditionOperator, valor string) gen.AutomationCondition {
	c := gen.AutomationCondition{Field: campo, Operator: op}
	if valor != "" {
		c.Value = &valor
	}
	return c
}

func tarefa(prazo, criada time.Duration, tipo int64) account.Tarefa {
	return account.Tarefa{
		ExternoID: 1, TipoID: tipo,
		Prazo:  agoraDoTeste.Add(prazo),
		Criada: agoraDoTeste.Add(criada),
	}
}

func TestTarefaAberta(t *testing.T) {
	comTarefa := ctxComTarefas(tarefa(2*time.Hour, -time.Hour, 1))
	if !avaliarCondicao(cond(gen.ConditionFieldTarefaAberta, gen.Eq, "true"), comTarefa) {
		t.Error("card com tarefa devia casar com tarefa_aberta eq")
	}
	if avaliarCondicao(cond(gen.ConditionFieldTarefaAberta, gen.Ne, "true"), comTarefa) {
		t.Error("card com tarefa não devia casar com tarefa_aberta ne")
	}

	// "não tem tarefa" é ne — é assim que se escreve a regra de cobrança.
	vazio := ctxComTarefas()
	if !avaliarCondicao(cond(gen.ConditionFieldTarefaAberta, gen.Ne, "true"), vazio) {
		t.Error("card sem tarefa devia casar com tarefa_aberta ne")
	}
}

func TestTarefaVencida(t *testing.T) {
	vencida := ctxComTarefas(tarefa(-3*time.Hour, -10*time.Hour, 1))
	emDia := ctxComTarefas(tarefa(5*time.Hour, -time.Hour, 1))

	if !avaliarCondicao(cond(gen.ConditionFieldTarefaVencida, gen.Eq, "true"), vencida) {
		t.Error("prazo no passado é tarefa vencida")
	}
	if avaliarCondicao(cond(gen.ConditionFieldTarefaVencida, gen.Eq, "true"), emDia) {
		t.Error("prazo no futuro não é vencida")
	}
	if avaliarCondicao(cond(gen.ConditionFieldTarefaVencida, gen.Eq, "true"), ctxComTarefas()) {
		t.Error("card sem tarefa não tem tarefa vencida")
	}
}

// TestPertoDeVencer: o mesmo campo cobre "perto de vencer" e "já venceu",
// porque as horas ficam negativas depois do prazo.
func TestPertoDeVencer(t *testing.T) {
	casos := []struct {
		nome  string
		prazo time.Duration
		op    gen.ConditionOperator
		valor string
		quer  bool
	}{
		{"vence em 1h casa com lte 2", time.Hour, gen.Lte, "2", true},
		{"vence em 5h não casa com lte 2", 5 * time.Hour, gen.Lte, "2", false},
		{"venceu há 3h casa com lte 0", -3 * time.Hour, gen.Lte, "0", true},
		{"vence em 1h não casa com lte 0", time.Hour, gen.Lte, "0", false},
		{"vence em 10h casa com gte 8", 10 * time.Hour, gen.Gte, "8", true},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			got := avaliarCondicao(
				cond(gen.ConditionFieldTarefaVenceEmHoras, c.op, c.valor),
				ctxComTarefas(tarefa(c.prazo, -time.Hour, 1)))
			if got != c.quer {
				t.Errorf("= %v, queria %v", got, c.quer)
			}
		})
	}
}

// TestCardSemTarefaNaoCasaNumerico: a regra que protege o operador. Sem isto,
// "vence em menos de 2h" dispararia em todo card sem tarefa nenhuma.
func TestCardSemTarefaNaoCasaNumerico(t *testing.T) {
	vazio := ctxComTarefas()
	for _, campo := range []gen.ConditionField{
		gen.ConditionFieldTarefaVenceEmHoras,
		gen.ConditionFieldTarefaCriadaHaHoras,
	} {
		for _, op := range []gen.ConditionOperator{gen.Lte, gen.Gte, gen.Eq, gen.Ne} {
			if avaliarCondicao(cond(campo, op, "2"), vazio) {
				t.Errorf("%s %s casou num card sem tarefa", campo, op)
			}
		}
	}
}

// TestPrazoMaisProximoManda: card com várias tarefas responde pela que vence
// primeiro — é a que o vendedor precisa ver.
func TestPrazoMaisProximoManda(t *testing.T) {
	c := ctxComTarefas(
		tarefa(48*time.Hour, -time.Hour, 1),
		tarefa(1*time.Hour, -time.Hour, 1),
		tarefa(10*time.Hour, -time.Hour, 1),
	)
	if !avaliarCondicao(cond(gen.ConditionFieldTarefaVenceEmHoras, gen.Lte, "2"), c) {
		t.Error("devia responder pela tarefa que vence em 1h")
	}
}

// TestCriadaHaUsaAMaisRecente: "acabou de ser criada" é pergunta sobre a
// última tarefa, não sobre a mais velha esquecida no card.
func TestCriadaHaUsaAMaisRecente(t *testing.T) {
	c := ctxComTarefas(
		tarefa(5*time.Hour, -72*time.Hour, 1),
		tarefa(5*time.Hour, -30*time.Minute, 1),
	)
	if !avaliarCondicao(cond(gen.ConditionFieldTarefaCriadaHaHoras, gen.Lte, "1"), c) {
		t.Error("a mais recente tem 30 min; devia casar com lte 1")
	}
}

// TestCondicaoRestritaAoTipo: "a reunião está perto" não pode casar com uma
// ligação de follow-up.
func TestCondicaoRestritaAoTipo(t *testing.T) {
	reuniao := int64(2)
	c := ctxComTarefas(
		tarefa(1*time.Hour, -time.Hour, 1),  // contato, vence já
		tarefa(48*time.Hour, -time.Hour, 2), // reunião, longe
	)
	so := cond(gen.ConditionFieldTarefaVenceEmHoras, gen.Lte, "2")
	so.TaskTypeID = &reuniao
	if avaliarCondicao(so, c) {
		t.Error("olhou a tarefa de contato mesmo restrita à reunião")
	}

	semTipo := cond(gen.ConditionFieldTarefaVenceEmHoras, gen.Lte, "2")
	if !avaliarCondicao(semTipo, c) {
		t.Error("sem tipo, devia olhar todas e casar pela de contato")
	}
}

// TestUsaTarefaAutorizaAIdaAoCRM: ler tarefa é uma requisição por conversa;
// regra que não pergunta por tarefa não pode pagar por ela.
func TestUsaTarefaAutorizaAIdaAoCRM(t *testing.T) {
	semTarefa := []gen.AutomationCondition{
		cond(gen.ConditionFieldMensagem, gen.Contains, "oi"),
		cond(gen.ConditionFieldHoras, gen.Gte, "4"),
	}
	if usaTarefa(semTarefa) {
		t.Error("regra sem condição de tarefa não devia pedir as tarefas")
	}
	if !usaTarefa(append(semTarefa, cond(gen.ConditionFieldTarefaVencida, gen.Eq, "true"))) {
		t.Error("uma condição de tarefa basta para autorizar a leitura")
	}
}
