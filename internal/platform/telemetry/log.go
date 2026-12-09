// Package telemetry configura o logging estruturado do processo.
//
// Toda linha de log sai em JSON com os campos que tornam um incidente
// investigável: account_id, conversation_id e trace_id. A §10 do plano
// depende disso — sem o account_id no log não dá para responder "esse
// cliente específico está com erro no Kommo?".
package telemetry

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

type contextKey string

const (
	keyRequestID      contextKey = "request_id"
	keyAccountID      contextKey = "account_id"
	keyConversationID contextKey = "conversation_id"
	keyUserID         contextKey = "user_id"
)

// NewLogger devolve o logger raiz do processo.
// Em desenvolvimento o texto é legível; em produção é JSON para o CloudWatch.
func NewLogger(level, env, service string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: parseLevel(level)}

	var h slog.Handler
	if env == "development" {
		h = slog.NewTextHandler(os.Stdout, opts)
	} else {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}

	return slog.New(&contextHandler{Handler: h}).With(
		slog.String("service", service),
		slog.String("env", env),
	)
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// contextHandler promove os identificadores do contexto para campos do log,
// de modo que quem chama o logger não precisa lembrar de repassá-los.
type contextHandler struct{ slog.Handler }

func (h *contextHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, k := range []contextKey{keyRequestID, keyAccountID, keyConversationID, keyUserID} {
		if v, ok := ctx.Value(k).(string); ok && v != "" {
			r.AddAttrs(slog.String(string(k), v))
		}
	}
	return h.Handler.Handle(ctx, r)
}

func (h *contextHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &contextHandler{Handler: h.Handler.WithAttrs(as)}
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{Handler: h.Handler.WithGroup(name)}
}

// Anotações de contexto. Os middlewares HTTP e os handlers de job chamam estas.

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keyRequestID, id)
}

func WithAccountID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keyAccountID, id)
}

func WithConversationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keyConversationID, id)
}

func WithUserID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keyUserID, id)
}

func RequestID(ctx context.Context) string {
	v, _ := ctx.Value(keyRequestID).(string)
	return v
}
