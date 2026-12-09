package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/platform/auth"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

func depsDeStream(t *testing.T, autoriza func(ctx context.Context, usuarioID, contaID uuid.UUID) error) (Deps, *auth.Issuer) {
	t.Helper()
	issuer := auth.NewIssuer("segredo-de-teste-com-32-bytes!!", 15*time.Minute, time.Hour)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return Deps{
		Log:            log,
		Issuer:         issuer,
		Eventos:        sse.NewHub(nil, log),
		AutorizarConta: autoriza,
	}, issuer
}

// proximoQueNaoDeveRodar falha o teste se o interceptador deixar a requisição
// do stream vazar para o router de trás.
func proximoQueNaoDeveRodar(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a requisição do stream vazou para o próximo handler")
	})
}

func TestStreamAutenticaPorCookie(t *testing.T) {
	conta := uuid.New()
	usuario := uuid.New()
	d, issuer := depsDeStream(t, func(_ context.Context, uID, cID uuid.UUID) error {
		if uID != usuario || cID != conta {
			return errors.New("conta errada")
		}
		return nil
	})
	token, err := issuer.IssueAccess(usuario, uuid.New(), "op@ex.com", false)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancelar := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/accounts/"+conta.String()+"/events", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: NomeCookieStream, Value: token})
	rec := httptest.NewRecorder()

	pronto := make(chan struct{})
	go func() {
		interceptarStream(d, proximoQueNaoDeveRodar(t)).ServeHTTP(rec, req)
		close(pronto)
	}()
	time.Sleep(100 * time.Millisecond)
	cancelar()
	<-pronto

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "retry: 3000") {
		t.Errorf("status=%d corpo=%q — o cookie kh_stream devia abrir o stream", rec.Code, rec.Body.String())
	}
}

func TestStreamSemCredencialRecusa(t *testing.T) {
	d, _ := depsDeStream(t, func(context.Context, uuid.UUID, uuid.UUID) error { return nil })
	req := httptest.NewRequest("GET", "/accounts/"+uuid.NewString()+"/events", nil)
	rec := httptest.NewRecorder()
	interceptarStream(d, proximoQueNaoDeveRodar(t)).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, queria 401", rec.Code)
	}
}

func TestStreamContaAlheiaViraNotFound(t *testing.T) {
	d, issuer := depsDeStream(t, func(context.Context, uuid.UUID, uuid.UUID) error {
		return errors.New("sem acesso")
	})
	token, _ := issuer.IssueAccess(uuid.New(), uuid.New(), "op@ex.com", false)
	req := httptest.NewRequest("GET", "/accounts/"+uuid.NewString()+"/events", nil)
	req.AddCookie(&http.Cookie{Name: NomeCookieStream, Value: token})
	rec := httptest.NewRecorder()
	interceptarStream(d, proximoQueNaoDeveRodar(t)).ServeHTTP(rec, req)
	// 404, não 403: não vazar a existência da conta.
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, queria 404", rec.Code)
	}
}

func TestRotasQueNaoSaoStreamPassamDireto(t *testing.T) {
	d, _ := depsDeStream(t, nil)
	passou := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		passou = true
		w.WriteHeader(http.StatusTeapot)
	})
	for _, caminho := range []string{
		"/accounts/" + uuid.NewString() + "/conversations",
		"/accounts/nao-e-uuid/events",
		"/healthz",
	} {
		passou = false
		rec := httptest.NewRecorder()
		interceptarStream(d, next).ServeHTTP(rec, httptest.NewRequest("GET", caminho, nil))
		if !passou {
			t.Errorf("%s: devia passar para o router", caminho)
		}
	}
}
