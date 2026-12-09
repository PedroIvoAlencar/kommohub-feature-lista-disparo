package handlers

import (
	"encoding/json"
	"testing"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// Regra herdada do v1 guarda TEXTO LIVRE em trigger_desc. paraAutomacao não
// pode deixar isso explodir no marshal da resposta (era o 500 da lista de
// automações em Notebooks/Rede Multi).
func TestParaAutomacaoTriggerDescTextoLegado(t *testing.T) {
	casos := []string{
		"houve resposta",      // o 'h' do erro "invalid character 'h'"
		"sem resposta em 24h", // texto puro
		"",                    // vazio
		`{não é json`,         // quase-json
	}
	for _, td := range casos {
		a := paraAutomacao(dbv1.AutomationRule{
			Name:        "regra",
			TriggerType: "mensagem_recebida",
			TriggerDesc: td,
			Conditions:  []byte("[]"),
			Actions:     []byte("[]"),
		})
		if _, err := json.Marshal(a); err != nil {
			t.Errorf("marshal falhou para trigger_desc %q: %v", td, err)
		}
	}
}

// JSON válido de verdade continua desserializando no config tipado.
func TestParaAutomacaoTriggerDescJSONValido(t *testing.T) {
	a := paraAutomacao(dbv1.AutomationRule{
		Name:        "regra",
		TriggerType: "sem_resposta",
		TriggerDesc: `{"minutes":30}`,
		Conditions:  []byte("[]"),
		Actions:     []byte("[]"),
	})
	if _, err := json.Marshal(a); err != nil {
		t.Fatalf("marshal falhou: %v", err)
	}
}
