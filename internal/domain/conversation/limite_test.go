package conversation

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDividirPorBytesCortaNasPalavrasEMedeEmBytes(t *testing.T) {
	// 300 palavras acentuadas: bem menos de 1000 caracteres por pedaço, mas
	// mais de 1000 bytes no total.
	texto := strings.TrimSpace(strings.Repeat("atenção ", 300))
	partes := DividirPorBytes(texto, 1000)
	if len(partes) < 3 {
		t.Fatalf("partes = %d; 300 × \"atenção\" passa de 2400 bytes", len(partes))
	}
	if strings.Join(partes, " ") != texto {
		t.Error("juntar as partes não devolveu o texto")
	}
	for i, p := range partes {
		if len(p) > 1000 || !utf8.ValidString(p) || strings.HasPrefix(p, " ") || strings.HasSuffix(p, " ") {
			t.Errorf("parte %d com %d bytes (válida %v): %q…", i, len(p), utf8.ValidString(p), p[:20])
		}
		if strings.Contains(p, "atençã ") || strings.HasSuffix(p, "atençã") {
			t.Errorf("parte %d partiu uma palavra", i)
		}
	}
}

func TestDividirPorBytesSemEspacoNaoParteCaractere(t *testing.T) {
	link := "https://loja.teste/produto?ref=" + strings.Repeat("é", 700)
	partes := DividirPorBytes(link, 1000)
	if len(partes) != 2 || strings.Join(partes, "") != link {
		t.Fatalf("partes = %d", len(partes))
	}
	for _, p := range partes {
		if len(p) > 1000 || !utf8.ValidString(p) {
			t.Errorf("parte com %d bytes, válida %v", len(p), utf8.ValidString(p))
		}
	}
	if got := DividirPorBytes("  oi  ", 1000); len(got) != 1 || got[0] != "oi" {
		t.Errorf("texto curto = %q", got)
	}
	if got := DividirPorBytes("   ", 1000); got != nil {
		t.Errorf("texto vazio = %q", got)
	}
}
