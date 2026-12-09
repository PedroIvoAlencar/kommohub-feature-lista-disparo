package sse

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// O modo solo é o de produção: sem Redis, o Publicar entrega direto aos
// inscritos do processo. É o caminho inteiro do tempo real de hoje.
func TestPublicarSemRedisEntregaLocal(t *testing.T) {
	h := NewHub(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	ch := h.inscrever(context.Background(), "conta-1")
	defer h.desinscrever("conta-1", ch)
	alheio := h.inscrever(context.Background(), "conta-2")
	defer h.desinscrever("conta-2", alheio)

	if err := h.Publicar(context.Background(), "conta-1", EventoMensagemCriada,
		map[string]any{"conversation_id": "abc"}); err != nil {
		t.Fatalf("publicar: %v", err)
	}

	select {
	case ev := <-ch:
		if ev.Tipo != EventoMensagemCriada || !strings.Contains(string(ev.Dados), "abc") {
			t.Errorf("evento = %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("o inscrito da conta não recebeu o evento")
	}

	select {
	case ev := <-alheio:
		t.Fatalf("evento vazou para outra conta: %+v", ev)
	default:
	}
}

// O Handler fala o dialeto do EventSource: retry na abertura, evento nomeado
// com o payload em data. É o que o navegador parseia do outro lado.
func TestHandlerFormataSSE(t *testing.T) {
	h := NewHub(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	ctx, cancelar := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/accounts/conta-1/events", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	pronto := make(chan struct{})
	go func() {
		h.Handler(rec, req, "conta-1")
		close(pronto)
	}()

	// Espera a inscrição existir antes de publicar.
	for i := 0; i < 100; i++ {
		h.mu.RLock()
		n := len(h.assinantes["conta-1"])
		h.mu.RUnlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := h.Publicar(context.Background(), "conta-1", EventoConversaAlterada,
		map[string]any{"conversation_id": "xyz"}); err != nil {
		t.Fatalf("publicar: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	cancelar()
	<-pronto

	corpo := rec.Body.String()
	if !strings.Contains(corpo, "retry: 3000") {
		t.Errorf("sem retry na abertura:\n%s", corpo)
	}
	if !strings.Contains(corpo, "event: conversation.updated") || !strings.Contains(corpo, `"conversation_id":"xyz"`) {
		t.Errorf("evento mal formatado:\n%s", corpo)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
}
