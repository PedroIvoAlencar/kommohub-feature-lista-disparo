package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestHashEVerificaSenha(t *testing.T) {
	const senha = "uma senha razoável com acentuação é ótima"

	hash, err := HashPassword(senha)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	if strings.Contains(hash, senha) {
		t.Fatal("a senha aparece em claro dentro do hash")
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("hash não está no formato PHC do argon2id: %q", hash)
	}

	if err := VerifyPassword(senha, hash); err != nil {
		t.Fatalf("a senha correta foi recusada: %v", err)
	}
	if err := VerifyPassword(senha+"x", hash); !errors.Is(err, ErrSenhaIncorreta) {
		t.Fatalf("esperava ErrSenhaIncorreta para senha errada, veio %v", err)
	}
}

// Salt aleatório por hash: duas contas com a mesma senha não podem ter o mesmo
// hash, senão um vazamento revela quem compartilha senha com quem.
func TestHashUsaSaltAleatorio(t *testing.T) {
	a, err := HashPassword("mesma-senha")
	if err != nil {
		t.Fatalf("primeiro hash: %v", err)
	}
	b, err := HashPassword("mesma-senha")
	if err != nil {
		t.Fatalf("segundo hash: %v", err)
	}

	if a == b {
		t.Fatal("a mesma senha gerou hashes idênticos")
	}
	if err := VerifyPassword("mesma-senha", b); err != nil {
		t.Fatalf("o segundo hash não valida: %v", err)
	}
}

func TestVerifyRecusaHashMalformado(t *testing.T) {
	for _, h := range []string{
		"",
		"não é um hash",
		"$argon2id$v=19$m=19456,t=2,p=1$salt-invalido",
		"$bcrypt$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
	} {
		if err := VerifyPassword("x", h); err == nil {
			t.Errorf("aceitou hash malformado: %q", h)
		}
	}
}

func TestNeedsRehash(t *testing.T) {
	atual, err := HashPassword("senha")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if NeedsRehash(atual) {
		t.Fatal("um hash recém-criado não deveria pedir rehash")
	}

	// Hash com custo abaixo do parâmetro atual precisa ser refeito no login.
	fraco := "$argon2id$v=19$m=4096,t=1,p=1$c29tZXNhbHRoZXJlMTI$" +
		strings.Repeat("A", 43)
	if !NeedsRehash(fraco) {
		t.Fatal("um hash com custo antigo deveria pedir rehash")
	}
}

func TestNewOpaqueTokenEhUnicoEUrlSafe(t *testing.T) {
	vistos := make(map[string]bool, 200)

	for range 200 {
		tok, err := NewOpaqueToken()
		if err != nil {
			t.Fatalf("NewOpaqueToken: %v", err)
		}
		if vistos[tok] {
			t.Fatal("token repetido")
		}
		vistos[tok] = true

		if strings.ContainsAny(tok, "+/= ") {
			t.Fatalf("token não é seguro para URL: %q", tok)
		}
		if len(tok) < 40 {
			t.Fatalf("token curto demais: %d caracteres", len(tok))
		}
	}
}

// ---------------------------------------------------------------- JWT

func TestEmiteEValidaAccessToken(t *testing.T) {
	iss := NewIssuer("um-segredo-de-teste-com-tamanho-suficiente", 15*time.Minute, 168*time.Hour)

	userID, orgID := uuid.New(), uuid.New()

	token, err := iss.IssueAccess(userID, orgID, "ana@empresa.com.br", false)
	if err != nil {
		t.Fatalf("IssueAccess: %v", err)
	}

	claims, err := iss.Parse(token)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if claims.UserID != userID {
		t.Errorf("UserID = %v, esperava %v", claims.UserID, userID)
	}
	if claims.OrgID != orgID {
		t.Errorf("OrgID = %v, esperava %v", claims.OrgID, orgID)
	}
	if claims.Email != "ana@empresa.com.br" {
		t.Errorf("Email = %q", claims.Email)
	}
	if claims.IsSuperAdmin {
		t.Error("IsSuperAdmin deveria ser falso")
	}
	if claims.Subject != userID.String() {
		t.Errorf("Subject = %q, esperava o id do usuário", claims.Subject)
	}
}

func TestParseRecusaTokenExpirado(t *testing.T) {
	iss := NewIssuer("segredo-de-teste-com-tamanho-suficiente", -time.Minute, time.Hour)

	token, err := iss.IssueAccess(uuid.New(), uuid.New(), "a@b.com", false)
	if err != nil {
		t.Fatalf("IssueAccess: %v", err)
	}

	if _, err := iss.Parse(token); !errors.Is(err, ErrTokenExpirado) {
		t.Fatalf("esperava ErrTokenExpirado, veio %v", err)
	}
}

func TestParseRecusaAssinaturaDeOutroSegredo(t *testing.T) {
	emissor := NewIssuer("segredo-verdadeiro-com-tamanho-ok", time.Hour, time.Hour)
	impostor := NewIssuer("outro-segredo-qualquer-tamanho-ok", time.Hour, time.Hour)

	token, err := impostor.IssueAccess(uuid.New(), uuid.New(), "a@b.com", true)
	if err != nil {
		t.Fatalf("IssueAccess: %v", err)
	}

	if _, err := emissor.Parse(token); !errors.Is(err, ErrTokenInvalido) {
		t.Fatalf("esperava ErrTokenInvalido, veio %v", err)
	}
}

// O alg "none" é a falha clássica de JWT: um token sem assinatura sendo aceito.
func TestParseRecusaAlgNone(t *testing.T) {
	iss := NewIssuer("segredo-de-teste-com-tamanho-suficiente", time.Hour, time.Hour)

	// {"alg":"none","typ":"JWT"}.{"sub":"x","iss":"kommohub"}.
	const forjado = "eyJhbGciOiJub25lIiwidHlwIjoiSldUIn0." +
		"eyJzdWIiOiJ4IiwiaXNzIjoia29tbW9odWIifQ."

	if _, err := iss.Parse(forjado); err == nil {
		t.Fatal("aceitou um token com alg=none")
	}
}

func TestParseRecusaLixo(t *testing.T) {
	iss := NewIssuer("segredo-de-teste-com-tamanho-suficiente", time.Hour, time.Hour)

	for _, tok := range []string{"", "abc", "a.b.c", "a.b"} {
		if _, err := iss.Parse(tok); err == nil {
			t.Errorf("aceitou token inválido: %q", tok)
		}
	}
}

func TestPermissoesDoPapel(t *testing.T) {
	casos := []struct {
		papel   Role
		escreve bool
		ehAdmin bool
	}{
		{RoleAdmin, true, true},
		{RoleOperator, true, false},
		{RoleViewer, false, false},
	}

	for _, c := range casos {
		if got := c.papel.PodeEscrever(); got != c.escreve {
			t.Errorf("%s.PodeEscrever() = %v, esperava %v", c.papel, got, c.escreve)
		}
		if got := c.papel.EhAdmin(); got != c.ehAdmin {
			t.Errorf("%s.EhAdmin() = %v, esperava %v", c.papel, got, c.ehAdmin)
		}
	}
}

// ---------------------------------------------------------------- bcrypt

// O banco de produção guarda bcrypt ($2a$10$). A v2 precisa autenticar esses
// usuários sem tocar nos dados.
func TestVerifyAceitaBcrypt(t *testing.T) {
	// Hash de "senha-de-teste" gerado com bcrypt custo 10.
	hash, err := bcryptDeTeste("senha-de-teste")
	if err != nil {
		t.Fatalf("gerando bcrypt: %v", err)
	}
	if !strings.HasPrefix(hash, "$2a$") && !strings.HasPrefix(hash, "$2b$") {
		t.Fatalf("o hash de teste não é bcrypt: %q", hash[:7])
	}

	if err := VerifyPassword("senha-de-teste", hash); err != nil {
		t.Fatalf("a senha correta foi recusada num hash bcrypt: %v", err)
	}
	if err := VerifyPassword("senha-errada", hash); !errors.Is(err, ErrSenhaIncorreta) {
		t.Fatalf("aceitou senha errada em bcrypt: %v", err)
	}
}

// bcrypt é mais fraco que o padrão atual, então pede rehash — mas quem age
// sobre isso precisa saber que o v1 não lê argon2id.
func TestBcryptPedeRehash(t *testing.T) {
	hash, err := bcryptDeTeste("qualquer")
	if err != nil {
		t.Fatalf("gerando bcrypt: %v", err)
	}
	if !NeedsRehash(hash) {
		t.Fatal("bcrypt deveria pedir rehash")
	}
}

func TestPrefixosBcryptReconhecidos(t *testing.T) {
	for _, p := range []string{"$2a$10$", "$2b$12$", "$2y$10$"} {
		if !ehBcrypt(p + "resto") {
			t.Errorf("não reconheceu o prefixo %q", p)
		}
	}
	if ehBcrypt("$argon2id$v=19$m=1,t=1,p=1$c2E$aGE") {
		t.Error("confundiu argon2id com bcrypt")
	}
}
