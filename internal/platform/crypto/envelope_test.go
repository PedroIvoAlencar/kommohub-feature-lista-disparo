package crypto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"
)

func chaveMestra(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		t.Fatalf("gerando chave: %v", err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	s, err := NewSealer(chaveMestra(t))
	if err != nil {
		t.Fatalf("NewSealer: %v", err)
	}

	segredo := []byte("eyJhbGciOiJIUzI1NiJ9.token-do-kommo-de-longa-duracao")
	const aad = "account:11111111-1111-1111-1111-111111111111:kommo_token"

	envelope, err := s.Seal(segredo, aad)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if bytes.Contains(envelope, segredo) {
		t.Fatal("o segredo aparece em claro dentro do envelope")
	}

	aberto, err := s.Open(envelope, aad)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(aberto, segredo) {
		t.Fatalf("abriu %q, esperava %q", aberto, segredo)
	}
}

// Cada Seal usa uma chave de dados nova, então o mesmo segredo cifrado duas
// vezes não gera o mesmo ciphertext. Sem isso, dá para saber que duas contas
// usam a mesma chave da OpenAI só olhando o banco.
func TestSealNaoEhDeterministico(t *testing.T) {
	s, _ := NewSealer(chaveMestra(t))

	a, err := s.Seal([]byte("sk-mesma-chave"), "aad")
	if err != nil {
		t.Fatalf("primeiro Seal: %v", err)
	}
	b, err := s.Seal([]byte("sk-mesma-chave"), "aad")
	if err != nil {
		t.Fatalf("segundo Seal: %v", err)
	}

	if bytes.Equal(a, b) {
		t.Fatal("dois Seal do mesmo valor produziram o mesmo ciphertext")
	}
}

// O AAD amarra o segredo ao dono. Um token copiado da linha de uma conta para
// a de outra não pode abrir.
func TestOpenRecusaAADdeOutraConta(t *testing.T) {
	s, _ := NewSealer(chaveMestra(t))

	envelope, err := s.Seal([]byte("token"), "account:aaa:kommo_token")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if _, err := s.Open(envelope, "account:bbb:kommo_token"); !errors.Is(err, ErrCorrupted) {
		t.Fatalf("esperava ErrCorrupted ao trocar o AAD, veio %v", err)
	}
}

func TestOpenRecusaChaveErrada(t *testing.T) {
	origem, _ := NewSealer(chaveMestra(t))
	outro, _ := NewSealer(chaveMestra(t))

	envelope, err := origem.Seal([]byte("token"), "aad")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if _, err := outro.Open(envelope, "aad"); !errors.Is(err, ErrCorrupted) {
		t.Fatalf("esperava ErrCorrupted com outra chave mestra, veio %v", err)
	}
}

func TestOpenRecusaEnvelopeAdulterado(t *testing.T) {
	s, _ := NewSealer(chaveMestra(t))

	envelope, err := s.Seal([]byte("token secreto"), "aad")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	casos := map[string][]byte{
		"payload alterado": flip(envelope, len(envelope)-1),
		"DEK alterada":     flip(envelope, 20),
		"versão alterada":  flip(envelope, 0),
		"truncado":         envelope[:len(envelope)-1],
		"vazio":            {},
	}

	for nome, corrompido := range casos {
		t.Run(nome, func(t *testing.T) {
			if _, err := s.Open(corrompido, "aad"); err == nil {
				t.Fatal("abriu um envelope corrompido")
			}
		})
	}
}

func flip(b []byte, i int) []byte {
	out := bytes.Clone(b)
	out[i] ^= 0xFF
	return out
}

func TestNewSealerExigeChaveDe32Bytes(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewSealer(make([]byte, n)); err == nil {
			t.Fatalf("aceitou chave de %d bytes", n)
		}
	}
}

func TestHint(t *testing.T) {
	casos := []struct{ entrada, esperado string }{
		{"", ""},
		{"abc", "····"},
		{"sk-proj-1234567890abcd", "····abcd"},
	}
	for _, c := range casos {
		if got := Hint(c.entrada); got != c.esperado {
			t.Errorf("Hint(%q) = %q, esperava %q", c.entrada, got, c.esperado)
		}
	}
}

// A dica nunca pode revelar o suficiente para reconstruir a chave.
func TestHintNaoVazaOSegredo(t *testing.T) {
	const chave = "sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	dica := Hint(chave)

	if len(dica) > 12 {
		t.Fatalf("dica longa demais: %q", dica)
	}
	if bytes.Contains([]byte(chave[:len(chave)-4]), []byte(dica)) {
		t.Fatalf("a dica %q casa com o miolo da chave", dica)
	}
}
