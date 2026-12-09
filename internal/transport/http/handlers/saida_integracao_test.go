package handlers

import "testing"

func TestFormatarPreco(t *testing.T) {
	for _, c := range []struct {
		v     float64
		moeda string
		quer  string
	}{
		{159.8, "BRL", "R$ 159,80"},
		{79900, "", "R$ 79.900,00"},
		{10.999, "BRL", "R$ 11,00"}, // a fração que arredonda para cima sobe o inteiro
		{1299.996, "BRL", "R$ 1.300,00"},
		{0.5, "BRL", "R$ 0,50"},
		{12.5, "USD", "USD 12.50"},
	} {
		if got := formatarPreco(c.v, c.moeda); got != c.quer {
			t.Errorf("formatarPreco(%v, %q) = %q, queria %q", c.v, c.moeda, got, c.quer)
		}
	}
}
