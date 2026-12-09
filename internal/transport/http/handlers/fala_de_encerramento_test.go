package handlers

import "testing"

// As falas reais da Sonhar de 20/10/2026 — as que o gatilho pegaria — e o que
// cada uma deve ser.
func TestEhFalaDeEncerramento(t *testing.T) {
	casos := []struct {
		texto, tipo string
		encerra     bool
	}{
		{"Tá bem Obrigada", "text", true},
		{"Ok", "text", true},
		{"👍🏽", "text", true},
		{"👏🏼", "text", true},
		{"Certo, obrigada", "text", true},
		{"obrigada", "text", true},
		{"Show de bola! Muito obrigado, Aparecido!", "text", true},
		// O que deixa o lead esperando.
		{"Quanto essa cama de casal?", "text", false},
		{"Estou aguardando o retorno de vocês", "text", false},
		{"sobre a entrega", "text", false},
		{"vai ser pix", "text", false},
		{"Intermediário", "text", false},
		{"Querida, eu só quero mesmo só o baú, porque o colchão eu já tenho", "text", false},
		{"Oi, bom dia, tudo bem? Conseguiu sim, viu? Muito obrigada", "text", false},
		{"sim", "text", false},
		{"", "document", false},         // o comprovante
		{"comprovante", "image", false}, // legenda de imagem
		{"ok, obrigado", "audio", true}, // áudio transcrito
	}
	for _, c := range casos {
		if got := ehFalaDeEncerramento(c.texto, c.tipo); got != c.encerra {
			t.Errorf("ehFalaDeEncerramento(%q, %q) = %v, queria %v", c.texto, c.tipo, got, c.encerra)
		}
	}
}
