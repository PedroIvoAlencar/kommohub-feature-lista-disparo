package handlers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// Os casos de formatação por tipo vivem em ficha_unidade_test.go (base da
// pirâmide); aqui ficam as regras de etapa e de ferramenta do agente.

func TestAplicarEtapaSoMoveOLiberado(t *testing.T) {
	// etapasLib já é só o liberado — id fora da lista (o modelo alucinou) NÃO move.
	s := &Servidor{}
	ext := int64(9)
	liberadas := []etapaLiberada{{ID: uuid.New(), Nome: "Agendado", Nota: "quando confirmar dia/hora", ExternalID: &ext}}
	conv := dbv1.Conversation{Stage: "Leads de entrada"}
	got := s.aplicarEtapaExtraida(context.Background(), conv, nil, 1, liberadas, uuid.New().String(), nil)
	if got != "etapa proposta não está liberada para a IA" {
		t.Errorf("id não liberado devia ser barrado, veio %q", got)
	}
}

func TestEtapasPermitidasMoverLeDoTool(t *testing.T) {
	id := uuid.New()
	nota := "mova quando fechar"
	tools, _ := json.Marshal([]map[string]any{
		{"name": "mover_card", "enabled": true, "allowed_stages": []map[string]any{
			{"stage_id": id.String(), "note": nota},
		}},
	})
	m := etapasPermitidasMover(dbv1.AiAgent{Tools: tools})
	if got, ok := m[id]; !ok || got != nota {
		t.Errorf("esperava %q liberada com nota %q, veio %v", id, nota, m)
	}
	// sem allowed_stages: nada liberado (a IA não move)
	vazio := etapasPermitidasMover(dbv1.AiAgent{Tools: json.RawMessage(`[{"name":"mover_card","enabled":true}]`)})
	if len(vazio) != 0 {
		t.Errorf("sem liberação devia ser vazio: %v", vazio)
	}
}

func TestAjustarPreencherCampoInjetaCampos(t *testing.T) {
	id := uuid.New()
	campos := []dbv1.CustomField{
		{ID: id, Name: "Produto de Interesse", FieldType: "select", Enums: json.RawMessage(`["Notebook","Desktop"]`), AiFillInstruction: "o que o lead quer"},
	}
	tools := []agent.Ferramenta{{Nome: "preencher_campo", Descricao: "Preenche um campo."}}
	got := ajustarPreencherCampo(tools, campos)
	if len(got) != 1 {
		t.Fatalf("esperava 1 ferramenta, veio %d", len(got))
	}
	d := got[0].Descricao
	for _, trecho := range []string{id.String(), "Produto de Interesse", "opções: Notebook; Desktop", "o que o lead quer"} {
		if !contains(d, trecho) {
			t.Errorf("descrição não tem %q: %s", trecho, d)
		}
	}
	// Sem campos, a ferramenta é retirada.
	if len(ajustarPreencherCampo(tools, nil)) != 0 {
		t.Error("sem campos, preencher_campo devia ser removida")
	}
}
