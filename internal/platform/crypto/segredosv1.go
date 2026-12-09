package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// AbridorV1 decifra os segredos guardados pelo sistema em produção.
//
// O v1 cifra o token do Kommo, a chave da OpenAI e os tokens do uazapi e grava o
// resultado em hex na coluna credentials.secret_ref. A chave é a SECRETS_KEY —
// 64 caracteres hexadecimais, ou seja 32 bytes: uma chave AES-256. (O nosso
// esquema novo lê a chave mestra como base64; o v1 usa hex. Interpretar errado
// é o que fazia a chave "ter 48 bytes".)
//
// O enquadramento do ciphertext é o padrão do Go para AES-GCM: nonce de 12 bytes
// no início, seguido do texto cifrado com a tag de 16 bytes ao final. Foi
// confirmado contra os dados reais — ver cmd/diagsegredos.
type AbridorV1 struct {
	aead cipher.AEAD
}

// NovoAbridorV1 monta o abridor a partir da SECRETS_KEY em hex.
func NovoAbridorV1(secretsKeyHex string) (*AbridorV1, error) {
	chave, err := hex.DecodeString(secretsKeyHex)
	if err != nil {
		return nil, fmt.Errorf("SECRETS_KEY não é hexadecimal: %w", err)
	}
	if len(chave) != 32 {
		return nil, fmt.Errorf("SECRETS_KEY precisa de 32 bytes (64 hex), tem %d", len(chave))
	}

	bloco, err := aes.NewCipher(chave)
	if err != nil {
		return nil, fmt.Errorf("montando cifra AES: %w", err)
	}
	aead, err := cipher.NewGCM(bloco)
	if err != nil {
		return nil, fmt.Errorf("montando GCM: %w", err)
	}
	return &AbridorV1{aead: aead}, nil
}

// Abrir decifra um secret_ref (hex) e devolve o valor em claro.
func (a *AbridorV1) Abrir(secretRefHex string) (string, error) {
	dados, err := hex.DecodeString(secretRefHex)
	if err != nil {
		return "", fmt.Errorf("secret_ref não é hexadecimal: %w", err)
	}

	ns := a.aead.NonceSize()
	if len(dados) < ns+a.aead.Overhead() {
		return "", ErrCorrupted
	}

	nonce, cifrado := dados[:ns], dados[ns:]
	claro, err := a.aead.Open(nil, nonce, cifrado, nil)
	if err != nil {
		return "", ErrCorrupted
	}
	return string(claro), nil
}

// Selar cifra um valor em claro no mesmo enquadramento que Abrir espera: nonce
// aleatório de 12 bytes seguido do texto cifrado, tudo em hex. É o que grava
// uma credencial nova de forma que o sistema em produção consiga lê-la — o
// oposto exato de Abrir, com a mesma chave e o mesmo formato.
func (a *AbridorV1) Selar(claro string) (string, error) {
	nonce := make([]byte, a.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("sorteando nonce: %w", err)
	}
	cifrado := a.aead.Seal(nil, nonce, []byte(claro), nil)
	return hex.EncodeToString(append(nonce, cifrado...)), nil
}

// ErrEsquemaDesconhecido é devolvido pelo diagnóstico quando nenhum
// enquadramento conhecido decifra o segredo.
var ErrEsquemaDesconhecido = errors.New("nenhum esquema conhecido decifrou o segredo")
