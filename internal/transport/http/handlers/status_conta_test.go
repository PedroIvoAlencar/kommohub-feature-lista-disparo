package handlers

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
)

// TestStatusDaConta_SimulacaoComBanco trava o fix do "não conectado": o status
// do Kommo vem da EXISTÊNCIA da credencial (e o do WhatsApp da instância), não
// de um valor cravado — conta conectada aparecia como não configurada.
func TestStatusDaConta_SimulacaoComBanco(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		t.Skip("defina VARREDURA_TEST_DB (Postgres com o schema v1) para rodar a simulação")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	// O Close entra ANTES dos outros Cleanups (LIFO): fechar o pool primeiro
	// deixaria a limpeza falhar em silêncio e vazar linhas entre execuções.
	t.Cleanup(db.Close)
	_ = slog.New(slog.NewTextHandler(io.Discard, nil))

	conectada := uuid.New()
	semToken := uuid.New()
	sufixo := conectada.String()[:8]
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM whatsapp_instances WHERE account_id IN ($1,$2)`,
			`DELETE FROM credentials WHERE account_id IN ($1,$2)`,
			`DELETE FROM accounts WHERE id IN ($1,$2)`,
		} {
			_, _ = db.Exec(ctx, sql, conectada, semToken)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Conectada','emp1-'||$2)`, conectada, sufixo)
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sem Token','emp2-'||$2)`, semToken, sufixo)
	mustExec(t, db, `INSERT INTO credentials (account_id, kind, secret_ref) VALUES ($1,'kommo_token','x')`, conectada)
	mustExec(t, db, `INSERT INTO whatsapp_instances (account_id, name, status, phone) VALUES ($1,'i','connected','5511')`, conectada)

	repo := postgres.NovoContaRepoV1(db)

	c1, err := repo.Buscar(ctx, conectada)
	if err != nil {
		t.Fatalf("buscar conectada: %v", err)
	}
	if c1.StatusKommo != "connected" {
		t.Errorf("conta com credencial: StatusKommo=%q, queria connected", c1.StatusKommo)
	}
	if c1.StatusZap != "connected" {
		t.Errorf("conta com instância: StatusZap=%q, queria connected", c1.StatusZap)
	}

	c2, err := repo.Buscar(ctx, semToken)
	if err != nil {
		t.Fatalf("buscar sem token: %v", err)
	}
	if c2.StatusKommo != "not_configured" {
		t.Errorf("conta sem credencial: StatusKommo=%q, queria not_configured", c2.StatusKommo)
	}
	if c2.StatusZap != "disconnected" {
		t.Errorf("conta sem instância: StatusZap=%q, queria disconnected", c2.StatusZap)
	}
}
