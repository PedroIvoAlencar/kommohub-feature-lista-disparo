package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

func acaoNotificar(t *testing.T, corpo map[string]any) gen.AutomationAction {
	t.Helper()
	corpo["type"] = "notificar_equipe"
	bruto, err := json.Marshal(corpo)
	if err != nil {
		t.Fatalf("montando a ação: %v", err)
	}
	var ac gen.AutomationAction
	if err := json.Unmarshal(bruto, &ac); err != nil {
		t.Fatalf("lendo a ação: %v", err)
	}
	return ac
}

// TestCanalQueNaoEnviaAgoraFalha: um canal sem entrega precisa DIZER que não
// entregou.
//
// Durante meses `notificar_equipe` com canal externo devolvia sucesso — "envio
// entra com o worker de notificações" — e a regra aparecia verde no histórico
// enquanto ninguém recebia nada. Foi assim que uma conta ficou esperando alerta
// de venda que nunca saiu.
func TestCanalQueNaoEnviaAgoraFalha_SimulacaoComBanco(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		t.Skip("defina VARREDURA_TEST_DB (Postgres com o schema v1) para rodar a simulação")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()

	conta := uuid.New()
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DELETE FROM notifications WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Notificar','')`, conta)

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	conv := dbv1.Conversation{ID: uuid.New(), Name: "Marina", Phone: "5583911110000"}

	res, ok := motor.acaoNotificarEquipe(ctx, conta, conv,
		acaoNotificar(t, map[string]any{"message": "Venda identificada", "channel": "email", "email": "x@y.com"}))
	if ok {
		t.Errorf("canal sem entrega não pode devolver sucesso; veio %q", res)
	}

	// Mesmo falhando o envio, o registro no painel existe: é o histórico de que
	// a notificação aconteceu.
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE account_id=$1`, conta).Scan(&n); err != nil {
		t.Fatalf("contar notificações: %v", err)
	}
	if n != 1 {
		t.Errorf("notificações gravadas = %d, queria 1", n)
	}
}

// TestWhatsAppSemTelefoneExplicaOQueFalta: a regra salva sem número diz o que
// falta, em vez de sumir em silêncio.
func TestWhatsAppSemTelefoneExplicaOQueFalta_SimulacaoComBanco(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		t.Skip("defina VARREDURA_TEST_DB (Postgres com o schema v1) para rodar a simulação")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()

	conta := uuid.New()
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DELETE FROM notifications WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Sem Fone','')`, conta)

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	conv := dbv1.Conversation{ID: uuid.New(), Name: "Marina"}

	res, ok := motor.acaoNotificarEquipe(ctx, conta, conv,
		acaoNotificar(t, map[string]any{"message": "Venda identificada", "channel": "whatsapp"}))
	if ok {
		t.Fatalf("sem telefone a ação não pode sair bem-sucedida; veio %q", res)
	}
	if !strings.Contains(res, "telefone") {
		t.Errorf("a mensagem devia dizer que falta o telefone; veio %q", res)
	}
}
