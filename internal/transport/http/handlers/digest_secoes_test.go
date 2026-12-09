package handlers

import "testing"

func TestSecoesParaPromptNaoVazaJSON(t *testing.T) {
	// jsonb do v1: {"numeros":true,"auditoria":false,...} — NUNCA pode ir cru pro
	// prompt (era a origem do relatório em JSON).
	got := secoesParaPrompt(`{"numeros":true,"sentimento":true,"auditoria":false,"destaques":true,"problemas":true}`)
	for _, ruim := range []string{"{", "}", "true", "false", ":"} {
		if contains(got, ruim) {
			t.Fatalf("lista de seções ainda tem %q: %s", ruim, got)
		}
	}
	// auditoria desligada não aparece; as ligadas viram rótulos legíveis.
	if contains(got, "Auditoria") || !contains(got, "Números do dia") || !contains(got, "Destaques") {
		t.Errorf("seções erradas: %s", got)
	}
	// vazio = todas as seções (padrão), ainda legível.
	if secoesParaPrompt("") == "" {
		t.Error("sem config deveria devolver as seções padrão")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
