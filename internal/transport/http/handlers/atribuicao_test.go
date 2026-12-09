package handlers

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRodizioDistribuiEmVolta_SimulacaoComBanco: o rodízio dá um lead para cada
// pessoa da fila, em ordem, e volta ao primeiro — ninguém leva dois enquanto
// alguém não levou nenhum. O cursor vive no banco, então a volta acontece mesmo
// se cada lead cair num processo diferente.
func TestRodizioDistribuiEmVolta_SimulacaoComBanco(t *testing.T) {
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
	ana, bruno, viewer := uuid.New(), uuid.New(), uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM assignment_config WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM account_members WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
		_, _ = db.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{ana, bruno, viewer})
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Rodizio','')`, conta)
	criarMembro := func(id uuid.UUID, nome, papel string) {
		mustExec(t, db, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,$3,'x')`,
			id, nome+"-"+id.String()[:8]+"@exemplo.com", nome)
		mustExec(t, db, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,$3)`, conta, id, papel)
	}
	// A ordem da fila é a de entrada na conta: Ana, depois Bruno.
	criarMembro(ana, "Ana", "operator")
	criarMembro(bruno, "Bruno", "admin")
	criarMembro(viewer, "Vera", "viewer") // só lê: NUNCA recebe lead

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})

	// Três leads entram na fila de dois: Ana, Bruno, Ana de novo.
	var donos []uuid.UUID
	for i := 0; i < 3; i++ {
		conv := uuid.New()
		mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,$3,$4)`,
			conv, conta, "Lead", "551190000000"+string(rune('0'+i)))
		donos = append(donos, motor.distribuirNoRodizio(ctx, conta, conv))
	}
	if donos[0] != ana || donos[1] != bruno || donos[2] != ana {
		t.Errorf("o rodízio devia dar Ana → Bruno → Ana, veio %v", donos)
	}
	for _, d := range donos {
		if d == viewer {
			t.Fatal("viewer recebeu lead — quem só lê não atende")
		}
	}

	// A carga aparece no seletor: Ana com 2, Bruno com 1.
	elegiveis, err := motor.q().ListarElegiveisV1(ctx, conta)
	if err != nil {
		t.Fatalf("listar elegíveis: %v", err)
	}
	if len(elegiveis) != 2 {
		t.Fatalf("elegíveis = %d, queria 2 (viewer fora)", len(elegiveis))
	}
	carga := map[uuid.UUID]int64{}
	for _, e := range elegiveis {
		carga[e.UserID] = e.LeadsAbertos
	}
	if carga[ana] != 2 || carga[bruno] != 1 {
		t.Errorf("carga = Ana %d / Bruno %d, queria 2 e 1", carga[ana], carga[bruno])
	}
}

// TestDistribuicaoNaoRoubaLeadComDono_SimulacaoComBanco: quem já tem
// responsável não entra no rodízio de novo — nem no gancho automático, nem
// pela ação de automação.
func TestDistribuicaoNaoRoubaLeadComDono_SimulacaoComBanco(t *testing.T) {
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
	ana, bruno := uuid.New(), uuid.New()
	convID := uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM assignment_config WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM account_members WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
		_, _ = db.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{ana, bruno})
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Dono','')`, conta)
	for _, m := range []struct {
		id   uuid.UUID
		nome string
	}{{ana, "Ana"}, {bruno, "Bruno"}} {
		mustExec(t, db, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,$3,'x')`,
			m.id, m.nome+"-"+m.id.String()[:8]+"@exemplo.com", m.nome)
		mustExec(t, db, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'operator')`, conta, m.id)
	}
	// A conversa já nasce com dono (Bruno) e a conta distribui na criação.
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, assignee_user_id) VALUES ($1,$2,'Lead','5511911111111',$3)`,
		convID, conta, bruno)
	mustExec(t, db, `INSERT INTO assignment_config (account_id, enabled, on_create, on_handoff) VALUES ($1,true,true,true)`, conta)

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	conv := buscarConv(t, db, convID)
	conv.AssigneeUserID = pgUUID(bruno)

	motor.distribuirSeConfigurado(ctx, conta, conv, "criacao")
	res, ok := motor.acaoDistribuirLead(ctx, conta, conv)
	if !ok {
		t.Errorf("a ação devia sair bem-sucedida ao encontrar lead com dono, veio %q", res)
	}

	var dono uuid.UUID
	if err := db.QueryRow(ctx, `SELECT assignee_user_id FROM conversations WHERE id=$1`, convID).Scan(&dono); err != nil {
		t.Fatalf("ler responsável: %v", err)
	}
	if dono != bruno {
		t.Errorf("o lead trocou de dono (%s); o rodízio não tira de quem já está com ele", dono)
	}
}
