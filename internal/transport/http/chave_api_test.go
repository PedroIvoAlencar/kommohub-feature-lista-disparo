package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
)

// A lista vem do contrato embutido. Este teste é o que avisa quando alguém
// marca (ou desmarca) uma operação com apiKeyAuth sem perceber o que libera.
func TestOperacoesComChaveVemDoContrato(t *testing.T) {
	ops, err := OperacoesComChave()
	if err != nil {
		t.Fatalf("lendo o contrato: %v", err)
	}
	liberadas := []string{
		"listpipelines", "liststages", "listallstages", "listfields", "listtags",
		"listleads", "createlead", "getlead", "updatelead",
		"listcontacts", "createcontact", "getcontact", "updatecontact",
		"listconversations", "getconversation", "listmessages", "sendmessage",
		"listautomations", "getautomation",
	}
	for _, op := range liberadas {
		if !ops[op] {
			t.Errorf("%s deveria aceitar chave de API", op)
		}
	}
	if len(ops) != len(liberadas) {
		t.Errorf("o contrato libera %d operações para chave, o teste conhece %d — revise a lista: %v", len(ops), len(liberadas), ops)
	}
	// Administração nunca aceita chave: uma chave não cria outra nem mexe em
	// quem entra na conta.
	for _, op := range []string{"createapikey", "listapikeys", "revokeapikey", "listmembers", "addmember", "createautomation", "deleteaccount", "setopenaikey"} {
		if ops[op] {
			t.Errorf("%s não pode aceitar chave de API", op)
		}
	}
}

// requisicaoNaRota monta a requisição como o chi a entrega aos middlewares
// strict: com o account_id da rota já resolvido.
func requisicaoNaRota(metodo, contaDaRota string, chave *IdentidadeDaChave) *http.Request {
	r := httptest.NewRequest(metodo, "/accounts/"+contaDaRota+"/leads", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("account_id", contaDaRota)
	ctx := context.WithValue(r.Context(), chi.RouteCtxKey, rc)
	if chave != nil {
		ctx = context.WithValue(ctx, ctxChave, *chave)
	}
	return r.WithContext(ctx)
}

func TestRestringirChave(t *testing.T) {
	conta := uuid.New()
	permitidas := map[string]bool{"listleads": true, "createlead": true}
	operacao := &IdentidadeDaChave{ChaveID: uuid.New(), ContaID: conta, UsuarioID: uuid.New()}
	leitura := &IdentidadeDaChave{ChaveID: uuid.New(), ContaID: conta, UsuarioID: uuid.New(), SoLeitura: true}

	casos := []struct {
		nome        string
		operationID string
		metodo      string
		conta       string
		chave       *IdentidadeDaChave
		status      int
		code        string
	}{
		{"JWT passa em qualquer operação", "ListMembers", http.MethodGet, conta.String(), nil, 0, ""},
		{"chave na operação liberada", "ListLeads", http.MethodGet, conta.String(), operacao, 0, ""},
		{"chave de operação escreve", "CreateLead", http.MethodPost, conta.String(), operacao, 0, ""},
		{"chave fora da lista", "ListMembers", http.MethodGet, conta.String(), operacao, http.StatusForbidden, "api_key_not_allowed"},
		{"chave em outra conta", "ListLeads", http.MethodGet, uuid.New().String(), operacao, http.StatusNotFound, "not_found"},
		{"chave com conta ilegível", "ListLeads", http.MethodGet, "nao-e-uuid", operacao, http.StatusNotFound, "not_found"},
		{"chave de leitura lê", "ListLeads", http.MethodGet, conta.String(), leitura, 0, ""},
		{"chave de leitura não escreve", "CreateLead", http.MethodPost, conta.String(), leitura, http.StatusForbidden, "api_key_read_only"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			chamou := false
			proximo := func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
				chamou = true
				return "ok", nil
			}
			r := requisicaoNaRota(c.metodo, c.conta, c.chave)
			h := RestringirChave(permitidas)(proximo, c.operationID)
			_, err := h(r.Context(), httptest.NewRecorder(), r, nil)

			if c.status == 0 {
				if err != nil || !chamou {
					t.Fatalf("deveria passar: chamou=%v err=%v", chamou, err)
				}
				return
			}
			if chamou {
				t.Fatal("o handler rodou para uma chave que devia ser barrada")
			}
			var e *ErroAPI
			if !errors.As(err, &e) || e.Status != c.status || e.Code != c.code {
				t.Fatalf("queria %d %s, veio %v", c.status, c.code, err)
			}
		})
	}
}

func TestAutenticarComChave(t *testing.T) {
	issuer := auth.NewIssuer("segredo-de-teste-com-32-bytes!!", 15*time.Minute, time.Hour)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	conta, autor := uuid.New(), uuid.New()

	autenticador := func(_ context.Context, segredo string) (IdentidadeDaChave, bool, error) {
		switch segredo {
		case "kh_valida":
			return IdentidadeDaChave{ChaveID: uuid.New(), ContaID: conta, UsuarioID: autor}, true, nil
		case "kh_quebra":
			return IdentidadeDaChave{}, false, errors.New("banco fora")
		default:
			return IdentidadeDaChave{}, false, nil
		}
	}

	chamar := func(chaves AutenticadorDeChave, token string, proximo http.Handler) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/accounts/"+conta.String()+"/leads", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		Autenticar(issuer, log, nil, chaves)(proximo).ServeHTTP(w, r)
		return w
	}
	naoDeveRodar := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("o handler rodou sem autenticação válida")
	})
	codigo := func(w *httptest.ResponseRecorder) string {
		var e Erro
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		return e.Code
	}

	if w := chamar(nil, "kh_valida", naoDeveRodar); w.Code != http.StatusUnauthorized || codigo(w) != "invalid_api_key" {
		t.Errorf("instalação sem chaves: %d %s", w.Code, codigo(w))
	}
	if w := chamar(autenticador, "kh_desconhecida", naoDeveRodar); w.Code != http.StatusUnauthorized || codigo(w) != "invalid_api_key" {
		t.Errorf("chave desconhecida: %d %s", w.Code, codigo(w))
	}
	if w := chamar(autenticador, "kh_quebra", naoDeveRodar); w.Code != http.StatusInternalServerError {
		t.Errorf("falha do banco devia ser 500, veio %d", w.Code)
	}

	rodou := false
	w := chamar(autenticador, "kh_valida", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		rodou = true
		claims, ok := ClaimsDo(r.Context())
		if !ok || claims.UserID != autor || claims.IsSuperAdmin {
			t.Errorf("claims da chave errados: %+v", claims)
		}
		if c, ok := ChaveDo(r.Context()); !ok || c.ContaID != conta {
			t.Errorf("a chave não chegou ao contexto: %+v", c)
		}
		// O token bruto serve ao cookie do stream; a chave não pode ir parar lá.
		if _, ok := TokenDo(r.Context()); ok {
			t.Error("a chave foi guardada como token de sessão")
		}
	}))
	if !rodou || w.Code != http.StatusOK {
		t.Errorf("chave válida não passou: %d", w.Code)
	}

	// Um JWT continua indo pelo caminho de sempre.
	token, err := issuer.IssueAccess(autor, uuid.Nil, "a@b.c", false)
	if err != nil {
		t.Fatal(err)
	}
	rodou = false
	chamar(autenticador, token, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		rodou = true
		if _, ok := ChaveDo(r.Context()); ok {
			t.Error("um JWT ganhou identidade de chave")
		}
	}))
	if !rodou {
		t.Error("o JWT deixou de autenticar")
	}
}
