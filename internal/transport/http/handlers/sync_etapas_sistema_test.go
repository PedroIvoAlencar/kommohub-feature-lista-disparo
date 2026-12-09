package handlers

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// TestSyncEtapasDeSistemaEmVariosFunis_SimulacaoComBanco trava o bug da
// bestlaser: no Kommo os status de fechamento (142 ganha, 143 perdida) são do
// SISTEMA e têm o MESMO id em todos os funis. Casando só por external_id, o
// segundo funil sincronizado ROUBAVA a etapa do primeiro — o funil que
// sincronizou antes ficava sem "Venda ganha"/"Venda perdida" no painel.
func TestSyncEtapasDeSistemaEmVariosFunis_SimulacaoComBanco(t *testing.T) {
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
	funilA := uuid.New()
	funilB := uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM pipeline_stages WHERE account_id=$1`,
			`DELETE FROM pipelines WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Sync','')`, conta)
	mustExec(t, db, `INSERT INTO pipelines (id, account_id, external_id, name, sort) VALUES ($1,$2,13788667,'Funil de vendas',0)`, funilA, conta)
	mustExec(t, db, `INSERT INTO pipelines (id, account_id, external_id, name, sort) VALUES ($1,$2,13841955,'Tráfego Pago',1)`, funilB, conta)

	q := dbv1.New(db)
	ganha, perdida := int64(142), int64(143)
	sistema := []account.Etapa{
		{ExternoID: &ganha, Nome: "Venda ganha", Ordem: 10000, SyncState: account.Sincronizado},
		{ExternoID: &perdida, Nome: "Venda perdida", Ordem: 11000, SyncState: account.Sincronizado},
	}

	// O sync roda funil a funil, como no import real.
	for _, funil := range []uuid.UUID{funilA, funilB} {
		for _, e := range sistema {
			if err := upsertEtapaImport(ctx, q, conta, funil, e); err != nil {
				t.Fatalf("upsert da etapa %q no funil %s: %v", e.Nome, funil, err)
			}
		}
	}

	// Cada funil fica com as SUAS duas — antes, o segundo levava as do primeiro.
	for _, caso := range []struct {
		funil uuid.UUID
		nome  string
	}{{funilA, "Funil de vendas"}, {funilB, "Tráfego Pago"}} {
		var n int
		if err := db.QueryRow(ctx,
			`SELECT count(*) FROM pipeline_stages WHERE account_id=$1 AND pipeline_id=$2 AND external_id IN (142,143)`,
			conta, caso.funil).Scan(&n); err != nil {
			t.Fatalf("contar etapas de %s: %v", caso.nome, err)
		}
		if n != 2 {
			t.Errorf("%s ficou com %d etapa(s) de fechamento, queria 2 (ganha e perdida)", caso.nome, n)
		}
	}

	// E o par (funil, status) identifica a etapa certa: o mesmo 142 resolve
	// para linhas diferentes conforme o funil do card.
	extA, extB := int64(13788667), int64(13841955)
	eA, err := q.BuscarEtapaDoCardV1(ctx, dbv1.BuscarEtapaDoCardV1Params{AccountID: conta, FunilExterno: &extA, EtapaExterna: &ganha})
	if err != nil {
		t.Fatalf("etapa do card no funil A: %v", err)
	}
	eB, err := q.BuscarEtapaDoCardV1(ctx, dbv1.BuscarEtapaDoCardV1Params{AccountID: conta, FunilExterno: &extB, EtapaExterna: &ganha})
	if err != nil {
		t.Fatalf("etapa do card no funil B: %v", err)
	}
	if eA.ID == eB.ID || eA.PipelineID != funilA || eB.PipelineID != funilB {
		t.Errorf("o status 142 devia resolver para a etapa de CADA funil (A=%s/%s B=%s/%s)", eA.ID, eA.PipelineID, eB.ID, eB.PipelineID)
	}
}
