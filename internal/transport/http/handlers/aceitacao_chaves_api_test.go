package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

type chaveLida struct {
	ID            string  `json:"id"`
	AccountID     string  `json:"account_id"`
	Name          string  `json:"name"`
	Role          string  `json:"role"`
	Hint          string  `json:"hint"`
	CreatedByName string  `json:"created_by_name"`
	LastUsedAt    *string `json:"last_used_at"`
	Secret        string  `json:"secret"`
}

// chamarCom faz a requisição com um token qualquer — JWT de outro usuário ou
// chave de API — pela mesma pilha HTTP da suíte.
func chamarCom(t *testing.T, s *suite, token, metodo, caminho string, corpo any) (int, []byte) {
	t.Helper()
	var leitor io.Reader
	if corpo != nil {
		b, err := json.Marshal(corpo)
		if err != nil {
			t.Fatal(err)
		}
		leitor = bytes.NewReader(b)
	}
	req, err := http.NewRequest(metodo, s.HTTP.URL+caminho, leitor)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("chamando %s %s: %v", metodo, caminho, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, b
}

// usuarioNaConta cria um login com o papel pedido na conta da suíte e devolve
// o id e um JWT dele — assinado com o mesmo segredo que a suíte usa.
func usuarioNaConta(t *testing.T, s *suite, papel auth.Role) (uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	mustExec(t, s.DB, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Outro Usuário','x')`,
		id, string(papel)+"-"+id.String()[:8]+"@suite.teste")
	mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,$3)`, s.ContaID, id, string(papel))
	t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, id) })
	issuer := auth.NewIssuer("segredo-de-teste-nao-use-fora-daqui", 15*time.Minute, time.Hour)
	token, err := issuer.IssueAccess(id, uuid.Nil, "outro@suite.teste", false)
	if err != nil {
		t.Fatal(err)
	}
	return id, token
}

func TestChavesDeAPI_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	conta := s.ContaID.String()
	prepararCatalogoDoCadastro(t, s)
	chaves := "/accounts/" + conta + "/api-keys"
	leads := "/accounts/" + conta + "/leads"

	// O admin cria uma chave de operação: o segredo vem uma vez só.
	st, corpo := s.fazerJSON(http.MethodPost, chaves, map[string]any{"name": " ERP ", "role": "operator"})
	if st != http.StatusCreated {
		t.Fatalf("criar chave: %d — %s", st, corpo)
	}
	op := lerJSON[chaveLida](t, corpo)
	if !strings.HasPrefix(op.Secret, "kh_") || op.Name != "ERP" || op.Role != "operator" ||
		op.AccountID != conta || op.CreatedByName != "Admin da Suite" || op.Hint != "····"+op.Secret[len(op.Secret)-4:] {
		t.Fatalf("chave criada fora do esperado: %+v", op)
	}
	var guardado []byte
	if err := s.DB.QueryRow(ctx, `SELECT hash FROM chaves_api WHERE id=$1`, op.ID).Scan(&guardado); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(guardado, []byte(op.Secret)) {
		t.Fatal("a chave em claro foi gravada no banco")
	}

	// A lista nunca devolve o segredo.
	st, corpo = s.fazerJSON(http.MethodGet, chaves, nil)
	if st != http.StatusOK || bytes.Contains(corpo, []byte(op.Secret)) || bytes.Contains(corpo, []byte(`"secret"`)) {
		t.Fatalf("listar: %d, e o segredo não pode aparecer — %s", st, corpo)
	}

	// Com a chave: lê, cria, e o último uso aparece.
	if st, corpo := chamarCom(t, s, op.Secret, http.MethodGet, leads, nil); st != http.StatusOK {
		t.Fatalf("listar leads com chave: %d — %s", st, corpo)
	}
	st, corpo = chamarCom(t, s, op.Secret, http.MethodPost, leads, map[string]any{"name": "Lead da API", "phone": "(31) 97777-6666"})
	if st != http.StatusCreated {
		t.Fatalf("criar lead com chave: %d — %s", st, corpo)
	}
	st, corpo = s.fazerJSON(http.MethodGet, chaves, nil)
	if lista := lerJSON[[]chaveLida](t, corpo); st != http.StatusOK || len(lista) != 1 || lista[0].LastUsedAt == nil {
		t.Errorf("o último uso não apareceu: %d — %s", st, corpo)
	}

	// O que a chave não alcança: administração, outra chave, outra conta.
	recusa := func(token, metodo, caminho string, corpoPedido any, status int, code string) {
		t.Helper()
		st, corpo := chamarCom(t, s, token, metodo, caminho, corpoPedido)
		if e := lerJSON[erroLido](t, corpo); st != status || e.Code != code {
			t.Errorf("%s %s → %d %s (%s); queria %d %s", metodo, caminho, st, e.Code, e.Error, status, code)
		}
	}
	recusa(op.Secret, http.MethodGet, "/accounts/"+conta+"/members", nil, http.StatusForbidden, "api_key_not_allowed")
	recusa(op.Secret, http.MethodPost, chaves, map[string]any{"name": "outra", "role": "operator"}, http.StatusForbidden, "api_key_not_allowed")
	recusa(op.Secret, http.MethodGet, "/me/permissions", nil, http.StatusForbidden, "api_key_not_allowed")

	outra := uuid.New()
	mustExec(t, s.DB, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Outra Conta','')`, outra)
	t.Cleanup(func() { _, _ = s.DB.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, outra) })
	recusa(op.Secret, http.MethodGet, "/accounts/"+outra.String()+"/leads", nil, http.StatusNotFound, "not_found")

	// Chave de leitura: lê e não escreve.
	st, corpo = s.fazerJSON(http.MethodPost, chaves, map[string]any{"name": "BI", "role": "viewer"})
	if st != http.StatusCreated {
		t.Fatalf("criar chave de leitura: %d — %s", st, corpo)
	}
	leitura := lerJSON[chaveLida](t, corpo)
	if st, corpo := chamarCom(t, s, leitura.Secret, http.MethodGet, leads, nil); st != http.StatusOK {
		t.Errorf("chave de leitura não leu: %d — %s", st, corpo)
	}
	recusa(leitura.Secret, http.MethodPost, leads, map[string]any{"phone": "31966665555"}, http.StatusForbidden, "api_key_read_only")

	// Revogada, para na hora.
	if st, corpo := s.fazerJSON(http.MethodDelete, chaves+"/"+op.ID, nil); st != http.StatusNoContent {
		t.Fatalf("revogar: %d — %s", st, corpo)
	}
	recusa(op.Secret, http.MethodGet, leads, nil, http.StatusUnauthorized, "invalid_api_key")
	if st, _ := s.fazerJSON(http.MethodDelete, chaves+"/"+op.ID, nil); st != http.StatusNotFound {
		t.Errorf("revogar de novo devia ser 404, veio %d", st)
	}

	// Validação e permissão de quem cria.
	recusa(s.Token, http.MethodPost, chaves, map[string]any{"name": "  ", "role": "operator"}, http.StatusUnprocessableEntity, "validation_failed")
	_, operador := usuarioNaConta(t, s, auth.RoleOperator)
	recusa(operador, http.MethodPost, chaves, map[string]any{"name": "minha", "role": "viewer"}, http.StatusForbidden, "forbidden")
	recusa(operador, http.MethodGet, chaves, nil, http.StatusForbidden, "forbidden")

	// A chave age em nome de quem a criou: sem o acesso dele, ela para.
	outroAdmin, tokenOutroAdmin := usuarioNaConta(t, s, auth.RoleAdmin)
	st, corpo = chamarCom(t, s, tokenOutroAdmin, http.MethodPost, chaves, map[string]any{"name": "do outro admin", "role": "operator"})
	if st != http.StatusCreated {
		t.Fatalf("o segundo admin criar chave: %d — %s", st, corpo)
	}
	doOutro := lerJSON[chaveLida](t, corpo)
	if st, _ := chamarCom(t, s, doOutro.Secret, http.MethodGet, leads, nil); st != http.StatusOK {
		t.Fatalf("a chave do segundo admin não funcionou: %d", st)
	}
	mustExec(t, s.DB, `DELETE FROM account_members WHERE account_id=$1 AND user_id=$2`, s.ContaID, outroAdmin)
	recusa(doOutro.Secret, http.MethodGet, leads, nil, http.StatusNotFound, "not_found")
}
