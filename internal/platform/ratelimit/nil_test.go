package ratelimit

import (
	"context"
	"testing"
)

// Um Limiter nil é o caso de produção sem Redis: precisa liberar, não estourar.
// Sem isso, o primeiro lead buscado no Kommo derrubaria a API com panic.
func TestLimiterNilLibera(t *testing.T) {
	var l *Limiter

	ok, espera, err := l.Allow(context.Background(), "kommo:x", KommoPorConta)
	if err != nil || !ok || espera != 0 {
		t.Fatalf("Allow com limiter nil = (%v, %v, %v), esperava (true, 0, nil)", ok, espera, err)
	}
	if err := l.Wait(context.Background(), "kommo:x", KommoPorConta); err != nil {
		t.Fatalf("Wait com limiter nil devolveu %v", err)
	}
}
