package kommo

import (
	"context"
	"net/http"
	"testing"
)

func TestListarWebhooks(t *testing.T) {
	// O inventário do corte v1→v2 depende de enxergar TODOS os destinos, com os
	// eventos de cada um — é o que permite recolocar um destino removido.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/webhooks": json200(`{
			"_embedded": {"webhooks": [
				{"id": 1, "destination": "https://v1.exemplo/hooks/kommo", "settings": ["add_lead"]},
				{"id": 2, "destination": "https://v2.exemplo/api/webhooks/kommo/abc", "settings": ["add_lead", "status_lead"]}
			]}
		}`),
	}))

	hooks, err := cliente.ListarWebhooks(context.Background())
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(hooks) != 2 {
		t.Fatalf("veio %d webhooks, queria 2", len(hooks))
	}
	if hooks[0].Destino != "https://v1.exemplo/hooks/kommo" {
		t.Errorf("destino = %q", hooks[0].Destino)
	}
	if len(hooks[1].Eventos) != 2 {
		t.Errorf("eventos = %v, queria os 2 do registro", hooks[1].Eventos)
	}
	if grav.em(t, 0).Metodo != http.MethodGet {
		t.Errorf("método = %s, queria GET", grav.em(t, 0).Metodo)
	}
}

func TestRemoverWebhook(t *testing.T) {
	// O Kommo remove por URL exata no corpo do DELETE, e responde 204 sem corpo
	// — o cliente não pode tropeçar na resposta vazia.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/webhooks": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		},
	}))

	if err := cliente.RemoverWebhook(context.Background(), "https://v1.exemplo/hooks/kommo"); err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	req := grav.em(t, 0)
	if req.Metodo != http.MethodDelete {
		t.Errorf("método = %s, queria DELETE", req.Metodo)
	}
	var corpo struct {
		Destination string `json:"destination"`
	}
	decodificar(t, req.Corpo, &corpo)
	if corpo.Destination != "https://v1.exemplo/hooks/kommo" {
		t.Errorf("destination = %q", corpo.Destination)
	}

	if err := cliente.RemoverWebhook(context.Background(), ""); err == nil {
		t.Error("remover sem destino deveria falhar antes de chamar o Kommo")
	}
}
