package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGeradorHermesFalaComARaizDoLiteLLM(t *testing.T) {
	var caminhos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caminhos = append(caminhos, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer admin" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		corpo, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(corpo, &p)
		switch r.URL.Path {
		case "/key/generate":
			if p["key_type"] != "llm_api" || p["key_alias"] != "kommohub-conta" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"key":"sk-nova","key_alias":"kommohub-conta"}`)
		case "/key/delete":
			w.WriteHeader(http.StatusNotFound) // apelido sem chave
		}
	}))
	defer srv.Close()

	// O endereço dos modelos termina em /v1; a administração fica na raiz.
	g := NovoGeradorHermes(srv.URL+"/v1/", "admin")
	chave, err := g.GerarChave(context.Background(), "kommohub-conta", map[string]string{"conta": "x"})
	if err != nil || chave != "sk-nova" {
		t.Fatalf("GerarChave = %q, %v", chave, err)
	}
	if err := g.ApagarChave(context.Background(), "kommohub-inexistente"); err != nil {
		t.Errorf("apagar apelido sem chave = %v; queria nil", err)
	}
	if caminhos[0] != "/key/generate" || caminhos[1] != "/key/delete" {
		t.Errorf("caminhos = %v", caminhos)
	}
	if _, err := NovoGeradorHermes(srv.URL, "outra").GerarChave(context.Background(), "a", nil); !errors.Is(err, ErrAdminHermesRecusado) {
		t.Errorf("chave de administrador errada = %v", err)
	}
	if NovoGeradorHermes(srv.URL, "") != nil || NovoGeradorHermes("", "admin") != nil {
		t.Error("sem endereço ou sem chave de administrador, o gerador tem de ser nulo")
	}
}
