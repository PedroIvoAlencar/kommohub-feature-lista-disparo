// Package auth cuida de senhas, tokens de acesso e do ciclo de refresh.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// ErrSenhaIncorreta é o único erro que Verify devolve para uma senha que não
// bate. Não distinga "usuário não existe" de "senha errada" na camada de cima:
// isso vira um oráculo de enumeração de contas.
var ErrSenhaIncorreta = errors.New("senha incorreta")

// Parâmetros do argon2id. Os valores seguem a recomendação do OWASP para
// 2ª opção (19 MiB, 2 iterações, 1 grau de paralelismo) e ficam gravados no
// próprio hash, de modo que subir os custos depois não invalida os hashes antigos.
type argonParams struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
	saltLength  uint32
	keyLength   uint32
}

var defaultParams = argonParams{
	memory:      19 * 1024,
	iterations:  2,
	parallelism: 1,
	saltLength:  16,
	keyLength:   32,
}

// HashPassword devolve o hash no formato PHC, que carrega os parâmetros:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>
func HashPassword(password string) (string, error) {
	p := defaultParams

	salt := make([]byte, p.saltLength)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("gerando salt: %w", err)
	}

	key := argon2.IDKey([]byte(password), salt, p.iterations, p.memory, p.parallelism, p.keyLength)

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.memory, p.iterations, p.parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword confere a senha contra o hash guardado.
//
// Aceita argon2id (o formato que emitimos) e bcrypt (o que o banco de produção
// tem hoje). Suportar os dois é o que permite a v2 autenticar os usuários que
// já existem sem tocar nos dados.
func VerifyPassword(password, encoded string) error {
	if ehBcrypt(encoded) {
		if err := bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password)); err != nil {
			return ErrSenhaIncorreta
		}
		return nil
	}
	return verificarArgon2(password, encoded)
}

// ehBcrypt reconhece os três prefixos que a família 2 usa.
func ehBcrypt(hash string) bool {
	return strings.HasPrefix(hash, "$2a$") ||
		strings.HasPrefix(hash, "$2b$") ||
		strings.HasPrefix(hash, "$2y$")
}

func verificarArgon2(password, encoded string) error {
	p, salt, want, err := decodeHash(encoded)
	if err != nil {
		return err
	}

	got := argon2.IDKey([]byte(password), salt, p.iterations, p.memory, p.parallelism, p.keyLength)

	if subtle.ConstantTimeCompare(got, want) != 1 {
		return ErrSenhaIncorreta
	}
	return nil
}

// NeedsRehash diz se o hash deveria ser regravado com os parâmetros atuais.
//
// CUIDADO ao agir sobre esta resposta enquanto o banco é compartilhado com o
// v1: regravar um bcrypt como argon2id deixa o v1 — que só conhece bcrypt —
// incapaz de autenticar o usuário. Ver acesso.NovoServicoSemEstado, que desliga
// o rehash por esse motivo.
func NeedsRehash(encoded string) bool {
	if ehBcrypt(encoded) {
		return true
	}

	p, _, _, err := decodeHash(encoded)
	if err != nil {
		return true
	}
	return p.memory < defaultParams.memory ||
		p.iterations < defaultParams.iterations ||
		p.keyLength < defaultParams.keyLength
}

// tetoDeBytesDoHash: os hashes que saem daqui têm 16 bytes de salt e 32 de
// chave. Bem acima disso o texto não foi gerado por nós — e o teto é o que
// torna provadamente segura a troca de len() para o uint32 do argon2.
const tetoDeBytesDoHash = 1024

func decodeHash(encoded string) (argonParams, []byte, []byte, error) {
	var p argonParams

	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return p, nil, nil, errors.New("hash de senha em formato desconhecido")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return p, nil, nil, fmt.Errorf("lendo versão do hash: %w", err)
	}
	if version != argon2.Version {
		return p, nil, nil, fmt.Errorf("versão do argon2 incompatível: %d", version)
	}

	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.iterations, &p.parallelism); err != nil {
		return p, nil, nil, fmt.Errorf("lendo parâmetros do hash: %w", err)
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil {
		return p, nil, nil, fmt.Errorf("decodificando salt: %w", err)
	}
	tamSalt := len(salt)
	if tamSalt > tetoDeBytesDoHash {
		return p, nil, nil, errors.New("salt do hash de senha maior que o possível")
	}
	p.saltLength = uint32(tamSalt)

	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil {
		return p, nil, nil, fmt.Errorf("decodificando hash: %w", err)
	}
	tamChave := len(key)
	if tamChave > tetoDeBytesDoHash {
		return p, nil, nil, errors.New("hash de senha maior que o possível")
	}
	p.keyLength = uint32(tamChave)

	return p, salt, key, nil
}

// NewOpaqueToken gera o valor de um refresh token ou de um link de recuperação
// de senha. É guardado hasheado — quem vaza o banco não consegue usar o token.
func NewOpaqueToken() (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", fmt.Errorf("gerando token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// bcryptDeTeste existe só para os testes gerarem um hash no formato legado.
// Não use em produção: emitimos argon2id.
func bcryptDeTeste(senha string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(senha), 10)
	return string(h), err
}

// HashPasswordBcryptParaTeste expõe o gerador legado para os testes de outros
// pacotes. Não usar em código de produção.
func HashPasswordBcryptParaTeste(senha string) (string, error) { return bcryptDeTeste(senha) }
