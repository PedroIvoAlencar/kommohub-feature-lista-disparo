// Package crypto protege os segredos de cada tenant em repouso.
//
// Cada conta guarda o token do Kommo, a chave da OpenAI e os tokens do servidor
// de WhatsApp. Nenhum deles pode voltar para o cliente, e nenhum deles pode ficar
// legível no banco. O esquema é envelope encryption: uma chave de dados (DEK)
// aleatória por segredo cifra o valor com AES-GCM, e a chave mestra cifra a DEK.
//
// Em produção a chave mestra é a data key do KMS. Em desenvolvimento é um valor
// fixo do ambiente, para que o local rode sem AWS.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// ErrCorrupted indica um ciphertext que não abre — chave errada, dado truncado
// ou adulterado. Nunca distinga os casos para quem chama: são todos "não abre".
var ErrCorrupted = errors.New("segredo corrompido ou chave incorreta")

// Sealer cifra e decifra segredos de tenant.
type Sealer struct {
	master cipher.AEAD
}

// NewSealer monta o cofre a partir da chave mestra de 32 bytes.
func NewSealer(masterKey []byte) (*Sealer, error) {
	if len(masterKey) != 32 {
		return nil, fmt.Errorf("chave mestra precisa de 32 bytes, recebeu %d", len(masterKey))
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("montando cifra da chave mestra: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("montando GCM da chave mestra: %w", err)
	}
	return &Sealer{master: aead}, nil
}

// Formato do envelope, concatenado:
//
//	[1]  versão
//	[12] nonce da DEK
//	[48] DEK cifrada pela chave mestra (32 bytes + 16 de tag)
//	[12] nonce do payload
//	[..] payload cifrado pela DEK
const (
	envelopeVersion   = 1
	nonceSize         = 12
	dekSize           = 32
	sealedDEKSize     = dekSize + 16
	envelopeHeaderLen = 1 + nonceSize + sealedDEKSize + nonceSize
)

// Seal cifra o segredo. O aad (additional authenticated data) amarra o
// ciphertext ao seu dono — passe algo como "account:<uuid>:kommo_token" para
// que um segredo copiado de uma conta para outra não abra.
func (s *Sealer) Seal(plaintext []byte, aad string) ([]byte, error) {
	dek := make([]byte, dekSize)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, fmt.Errorf("gerando chave de dados: %w", err)
	}

	dekNonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, dekNonce); err != nil {
		return nil, fmt.Errorf("gerando nonce da chave de dados: %w", err)
	}
	sealedDEK := s.master.Seal(nil, dekNonce, dek, []byte(aad))

	payloadAEAD, err := newAEAD(dek)
	if err != nil {
		return nil, err
	}
	payloadNonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, payloadNonce); err != nil {
		return nil, fmt.Errorf("gerando nonce do payload: %w", err)
	}
	sealedPayload := payloadAEAD.Seal(nil, payloadNonce, plaintext, []byte(aad))

	out := make([]byte, 0, envelopeHeaderLen+len(sealedPayload))
	out = append(out, envelopeVersion)
	out = append(out, dekNonce...)
	out = append(out, sealedDEK...)
	out = append(out, payloadNonce...)
	out = append(out, sealedPayload...)
	return out, nil
}

// Open decifra o segredo. O aad precisa ser exatamente o mesmo usado no Seal.
func (s *Sealer) Open(envelope []byte, aad string) ([]byte, error) {
	if len(envelope) < envelopeHeaderLen || envelope[0] != envelopeVersion {
		return nil, ErrCorrupted
	}

	p := 1
	dekNonce := envelope[p : p+nonceSize]
	p += nonceSize
	sealedDEK := envelope[p : p+sealedDEKSize]
	p += sealedDEKSize
	payloadNonce := envelope[p : p+nonceSize]
	p += nonceSize
	sealedPayload := envelope[p:]

	dek, err := s.master.Open(nil, dekNonce, sealedDEK, []byte(aad))
	if err != nil {
		return nil, ErrCorrupted
	}
	payloadAEAD, err := newAEAD(dek)
	if err != nil {
		return nil, ErrCorrupted
	}
	plaintext, err := payloadAEAD.Open(nil, payloadNonce, sealedPayload, []byte(aad))
	if err != nil {
		return nil, ErrCorrupted
	}
	return plaintext, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("montando cifra: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("montando GCM: %w", err)
	}
	return aead, nil
}

// Hint devolve a dica que o painel mostra no lugar do segredo.
// O v1 já faz isso e está certo: o valor nunca volta, só o suficiente para o
// usuário reconhecer qual chave está salva.
func Hint(secret string) string {
	const tail = 4
	switch {
	case secret == "":
		return ""
	case len(secret) <= tail:
		return "····"
	default:
		return "····" + secret[len(secret)-tail:]
	}
}
