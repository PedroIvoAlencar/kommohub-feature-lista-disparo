package handlers

import "testing"

func TestInterpolarVariaveis(t *testing.T) {
	casos := []struct {
		nota     string
		modelo   string
		nome     string
		telefone string
		quer     string
	}{
		{"nome composto vira o primeiro nome", "Oi {{nome}}! Tudo bem?", "Maria Das Dores", "5531988887777", "Oi Maria! Tudo bem?"},
		{"telefone entra inteiro", "Confirma o número {{telefone}}?", "Maria", "5531988887777", "Confirma o número 5531988887777?"},
		{"variável com espaços internos também casa", "Oi {{ nome }}!", "João Paulo", "55", "Oi João!"},
		{"nome com emoji perde o emoji", "Oi {{nome}}!", "Gihh🥰", "55", "Oi Gihh!"},
		{"telefone-como-nome some e a frase é ajeitada", "Oi {{nome}}! Passando para saber.", "553185143608", "553185143608", "Oi! Passando para saber."},
		{"emoji solto some e a frase é ajeitada", "Oi {{nome}}, tudo bem?", "❤", "55", "Oi, tudo bem?"},
		{"sem variável nenhuma, o texto passa intacto", "Oi, tudo bem?", "Maria", "55", "Oi, tudo bem?"},
		{"nome no meio da frase", "O {{nome}} ainda tem interesse?", "Carlos Silva", "55", "O Carlos ainda tem interesse?"},
	}
	for _, c := range casos {
		if got := interpolarVariaveis(c.modelo, c.nome, c.telefone); got != c.quer {
			t.Errorf("%s: interpolarVariaveis(%q, %q) = %q, queria %q", c.nota, c.modelo, c.nome, got, c.quer)
		}
	}
}

func TestPrimeiroNomeLegivel(t *testing.T) {
	casos := []struct{ nome, quer string }{
		{"Maria Das Dores", "Maria"},
		{"553185143608", ""},
		{"❤", ""},
		{".", ""},
		{"🙏🙌🏽", ""},
		{"Gihh🥰", "Gihh"},
		{"", ""},
		{"Marcinho Transportes 🚚❤️🙌🏻", "Marcinho"},
	}
	for _, c := range casos {
		if got := primeiroNomeLegivel(c.nome); got != c.quer {
			t.Errorf("primeiroNomeLegivel(%q) = %q, queria %q", c.nome, got, c.quer)
		}
	}
}
