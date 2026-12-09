package handlers

import (
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// TestMotivoDeNaoAtenderDizQualDeles: cada porta fechada tem seu próprio nome.
//
// Todas elas devolviam o mesmo `return` mudo, e de fora "a IA não responde"
// significava indistintamente: sem agente, agente desligado, lead em opt-out,
// conversa pausada ou conversa assumida. Descobrir qual exigia consultar o
// banco de produção linha a linha.
func TestMotivoDeNaoAtenderDizQualDeles(t *testing.T) {
	ligado := dbv1.AiAgent{Active: true}
	casos := []struct {
		nome      string
		temAgente bool
		agente    dbv1.AiAgent
		optOut    bool
		conv      dbv1.Conversation
		contem    string
	}{
		{"sem agente", false, dbv1.AiAgent{}, false, dbv1.Conversation{}, "não tem agente"},
		{"agente desligado", true, dbv1.AiAgent{Active: false}, false, dbv1.Conversation{}, "desligado"},
		{"opt-out", true, ligado, true, dbv1.Conversation{}, "opt-out"},
		{"pausada", true, ligado, false, dbv1.Conversation{Paused: true}, "pausada"},
		{"assumida", true, ligado, false, dbv1.Conversation{Human: true}, "assumida"},
	}
	for _, c := range casos {
		motivo := motivoDeNaoAtender(c.temAgente, c.agente, c.optOut, c.conv)
		if motivo == "" {
			t.Errorf("%s: devia ter motivo, veio vazio", c.nome)
			continue
		}
		if !strings.Contains(motivo, c.contem) {
			t.Errorf("%s: motivo %q não menciona %q", c.nome, motivo, c.contem)
		}
	}

	// Tudo em ordem: o agente atende, e nada é registrado.
	if motivo := motivoDeNaoAtender(true, ligado, false, dbv1.Conversation{}); motivo != "" {
		t.Errorf("conversa apta não devia ter motivo; veio %q", motivo)
	}
}

// TestPrecedenciaDoMotivo: a pausa vence a conversa assumida, e o agente
// desligado vence as duas — a mesma ordem em que o servidor decide. Sem isso o
// log apontaria para a causa errada e o cliente mexeria no lugar errado.
func TestPrecedenciaDoMotivo(t *testing.T) {
	tudoErrado := motivoDeNaoAtender(true, dbv1.AiAgent{Active: false}, true,
		dbv1.Conversation{Paused: true, Human: true})
	if !strings.Contains(tudoErrado, "desligado") {
		t.Errorf("com tudo fechado, o primeiro motivo é o agente desligado; veio %q", tudoErrado)
	}
}
