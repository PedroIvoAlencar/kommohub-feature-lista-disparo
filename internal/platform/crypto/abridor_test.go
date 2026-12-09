package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"io"
	"testing"
)

func TestAbridorV1RoundTrip(t *testing.T) {
	chave := aleatorio(t, 32)
	keyHex := hex.EncodeToString(chave)
	// cifra no mesmo enquadramento do v1: nonce(12)+ciphertext+tag(16)
	bloco, _ := aes.NewCipher(chave)
	aead, _ := cipher.NewGCM(bloco)
	nonce := aleatorio(t, 12)
	msg := []byte("eyJhbGciOiJIUzI1NiJ9.token-do-kommo")
	cifrado := aead.Seal(nonce, nonce, msg, nil)
	refHex := hex.EncodeToString(cifrado)
	a, err := NovoAbridorV1(keyHex)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Abrir(refHex)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(msg) {
		t.Fatalf("abriu %q", got)
	}
	// chave errada não abre
	outra := aleatorio(t, 32)
	a2, _ := NovoAbridorV1(hex.EncodeToString(outra))
	if _, err := a2.Abrir(refHex); err == nil {
		t.Fatal("abriu com chave errada")
	}
}

func aleatorio(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		t.Fatal(err)
	}
	return b
}
