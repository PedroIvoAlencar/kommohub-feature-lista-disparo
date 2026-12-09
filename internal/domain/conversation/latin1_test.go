package conversation

import "testing"

func TestParaLatin1(t *testing.T) {
	casos := []struct{ entrada, quer string }{
		{"Olá! A entrega é amanhã, às 14h.", "Olá! A entrega é amanhã, às 14h."},
		{"Seu pedido “chegou” — confira…", `Seu pedido "chegou" - confira...`},
		{"Chegou 🚚 !", "Chegou!"},
		{"Obrigado 😊\nQualquer dúvida, é só chamar 👍", "Obrigado\nQualquer dúvida, é só chamar"},
		{"• Nota fiscal\n• Rastreio", "- Nota fiscal\n- Rastreio"},
		{"Preço: R$ 79,90 ✓", "Preço: R$ 79,90 v"},
	}
	for _, c := range casos {
		got := ParaLatin1(c.entrada)
		if got != c.quer {
			t.Errorf("ParaLatin1(%q) = %q; queria %q", c.entrada, got, c.quer)
		}
		for _, r := range got {
			if r > 0xFF {
				t.Errorf("ParaLatin1(%q) deixou %q, fora do Latin-1", c.entrada, r)
			}
		}
	}
}
