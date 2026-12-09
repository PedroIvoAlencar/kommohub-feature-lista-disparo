package crypto

import "testing"

// A SECRETS_KEY do v1 tem 32 bytes em hex (64 chars). Chave de teste fixa.
const chaveTesteHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func TestSelarAbrirRoundTrip(t *testing.T) {
	a, err := NovoAbridorV1(chaveTesteHex)
	if err != nil {
		t.Fatalf("montando abridor: %v", err)
	}
	for _, claro := range []string{
		"", "sk-proj-abc123", "eyJhbGciOiJITEZS", "https://x.uazapi.com",
		"tem espaço e acentuação çãé", "36-char-uuid-0000-0000-000000000000",
	} {
		ref, err := a.Selar(claro)
		if err != nil {
			t.Fatalf("selando %q: %v", claro, err)
		}
		got, err := a.Abrir(ref)
		if err != nil {
			t.Fatalf("abrindo %q: %v", claro, err)
		}
		if got != claro {
			t.Fatalf("round-trip divergiu: selei %q, abri %q", claro, got)
		}
	}
}

// Dois selos do mesmo valor têm nonces diferentes: sem nonce fixo, sem
// vazamento de que dois segredos são iguais.
func TestSelarNonceAleatorio(t *testing.T) {
	a, _ := NovoAbridorV1(chaveTesteHex)
	r1, _ := a.Selar("mesmo-valor")
	r2, _ := a.Selar("mesmo-valor")
	if r1 == r2 {
		t.Fatal("dois selos idênticos: nonce não está aleatório")
	}
}
