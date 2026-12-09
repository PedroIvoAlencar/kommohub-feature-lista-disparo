package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// As automações herdadas da v1 falam outro dialeto.
//
// O acervo das contas que vieram do sistema antigo está gravado assim:
//
//	condição: {"op": "contains", "field": "mensagem", "value": "…"}
//	ação:     {"type": "mover_card", "args": {"etapa_destino": "Orçamento informado"}}
//
// E o motor da v2 espera:
//
//	condição: {"operator": "contains", "field": "mensagem", "value": "…"}
//	ação:     {"type": "mover_card", "stage_id": "<uuid>"}
//
// As duas diferenças são silenciosas e fatais. Sem `operator`, o operador chega
// vazio, cai no default do switch e a condição devolve false para TODA mensagem
// — a regra nunca casa. Sem `stage_id`, a ação procura a etapa pelo uuid zero e
// não acha nada. É por isso que quatro regras da AssisTech mostravam
// exec_total=0 desde sempre: nunca houve chance de rodar.
//
// Ler os dois dialetos é a rede. A conversão dos dados para o formato novo
// continua sendo o certo — dois formatos vivos é como se acumula o próximo
// problema —, mas ela mexe em dado de cliente num banco sem backup, e ninguém
// precisa esperar por isso para as regras voltarem a funcionar.

// condicoesDaRegra decodifica as condições aceitando as duas gerações.
func condicoesDaRegra(bruto []byte) []gen.AutomationCondition {
	if len(bruto) == 0 {
		return nil
	}
	var cruas []map[string]json.RawMessage
	if err := json.Unmarshal(bruto, &cruas); err != nil {
		return nil
	}
	for _, c := range cruas {
		// "op" é como a v1 chamava o operador. Só preenche quando "operator"
		// não veio: regra já convertida manda no que ela diz.
		if _, tem := c["operator"]; !tem {
			if v, temOp := c["op"]; temOp {
				c["operator"] = v
			}
		}
	}
	normalizado, err := json.Marshal(cruas)
	if err != nil {
		return nil
	}
	var conds []gen.AutomationCondition
	if err := json.Unmarshal(normalizado, &conds); err != nil {
		return nil
	}
	return conds
}

// acoesDaRegra decodifica as ações. Hoje só repassa — a tradução da ação de
// mover card precisa do banco (nome → id) e acontece na hora de executar, em
// etapaDaAcaoV1.
func acoesDaRegra(bruto []byte) []gen.AutomationAction {
	if len(bruto) == 0 {
		return nil
	}
	var acoes []gen.AutomationAction
	if err := json.Unmarshal(bruto, &acoes); err != nil {
		return nil
	}
	return acoes
}

// nomeDeEtapaV1 pesca o nome da etapa numa ação no formato antigo.
func nomeDeEtapaV1(ac gen.AutomationAction) string {
	bruto, err := json.Marshal(ac)
	if err != nil {
		return ""
	}
	var v1 struct {
		Args struct {
			EtapaDestino string `json:"etapa_destino"`
		} `json:"args"`
	}
	if err := json.Unmarshal(bruto, &v1); err != nil {
		return ""
	}
	return strings.TrimSpace(v1.Args.EtapaDestino)
}

// etapaDaAcaoV1 resolve a etapa de destino de uma ação que veio da v1.
//
// Devolve a etapa e um motivo legível quando não dá. Nome repetido entre funis
// é recusado de propósito: "Incoming leads" existe em todo funil, e escolher um
// no chute moveria o card para o lugar errado — erro pior do que não mover,
// porque some silenciosamente no meio do CRM do cliente.
func (s *Servidor) etapaDaAcaoV1(ctx context.Context, contaID uuid.UUID, ac gen.AutomationAction) (dbv1.PipelineStage, string) {
	nome := nomeDeEtapaV1(ac)
	if nome == "" {
		return dbv1.PipelineStage{}, "etapa de destino não encontrada"
	}
	achadas, err := s.q().EtapasPorNomeNaContaV1(ctx, dbv1.EtapasPorNomeNaContaV1Params{
		AccountID: contaID, Nome: nome,
	})
	if err != nil {
		return dbv1.PipelineStage{}, "falha ao procurar a etapa " + nome
	}
	switch len(achadas) {
	case 0:
		return dbv1.PipelineStage{}, "a etapa \"" + nome + "\" não existe nesta conta"
	case 1:
		return achadas[0], ""
	default:
		return dbv1.PipelineStage{}, "a etapa \"" + nome + "\" existe em mais de um funil desta conta; " +
			"reescreva a regra escolhendo a etapa pela tela para dizer qual delas é"
	}
}
