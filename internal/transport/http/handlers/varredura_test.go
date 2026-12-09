package handlers

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// kommoSim é o Kommo de mentira da simulação: um contato com o telefone e dois
// cards, sendo o 6621392 o mais antigo.
type kommoSim struct {
	account.KommoClient
	contatos []account.Contato
	leads    []account.Lead
}

func (k kommoSim) BuscarContatos(context.Context, string, int) (account.Pagina[account.Contato], error) {
	return account.Pagina[account.Contato]{Itens: k.contatos}, nil
}

func (k kommoSim) LeadsDoContato(context.Context, int64) ([]account.Lead, error) {
	return k.leads, nil
}

// TestVarredura_SimulacaoComBanco é a simulação de ponta a ponta: banco de
// verdade (schema v1) + Kommo de mentira. Prova o dry-run (acha, não grava) e o
// --gravar (reaponta para o card mais antigo). Roda só com VARREDURA_TEST_DB.
func TestVarredura_SimulacaoComBanco(t *testing.T) {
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
	convDup := uuid.New()    // aponta para a cópia (8230490) — deve ser corrigida
	convOk := uuid.New()     // já no mais antigo (6621392) — não muda
	convSemTel := uuid.New() // sem telefone — não dá para ancorar

	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim',$2)`, conta, "sim-"+conta.String()[:8])
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'Dup','5511999998888',8230490)`, convDup, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'Ok','5511999998888',6621392)`, convOk, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'SemTel','',NULL)`, convSemTel, conta)

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.DiscardHandler)})
	kc := kommoSim{
		contatos: []account.Contato{{ExternoID: 55, Telefone: "+55 (11) 99999-8888"}},
		leads: []account.Lead{
			{ExternoID: 8230490, Criado: time.Unix(2000, 0)},
			{ExternoID: 6621392, Criado: time.Unix(1000, 0)},
		},
	}

	// 1) DRY-RUN: acha 1 duplicata e NÃO grava.
	rel, err := motor.VarrerComKommo(ctx, conta, kc, false, false, time.Time{}, 0)
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if rel.Examinadas != 3 || rel.SemTelefone != 1 || rel.EmDuplicata != 1 || rel.Corrigidas != 0 {
		t.Fatalf("dry-run relatório = %+v (queria 3 exam, 1 sem tel, 1 dup, 0 corrig)", rel)
	}
	// O card vinculado (8230490) É um card do telefone — dedup, não reancoragem.
	if len(rel.Reancoragens) != 0 {
		t.Fatalf("Reancoragens = %+v (dedup do mesmo telefone não é reancoragem)", rel.Reancoragens)
	}
	if got := leadDe(t, db, convDup); got != 8230490 {
		t.Fatalf("dry-run não podia gravar; convDup = %d, ainda devia ser 8230490", got)
	}

	// 2) GRAVAR: reaponta a duplicata para o card mais antigo.
	rel, err = motor.VarrerComKommo(ctx, conta, kc, true, false, time.Time{}, 0)
	if err != nil {
		t.Fatalf("gravar: %v", err)
	}
	if rel.EmDuplicata != 1 || rel.Corrigidas != 1 {
		t.Fatalf("gravar relatório = %+v (queria 1 dup, 1 corrig)", rel)
	}
	// A trilha de reversão precisa registrar o de→para de CADA correção: sem ela,
	// não há como desfazer num banco sem backup.
	if len(rel.Aplicadas) != 1 {
		t.Fatalf("Aplicadas = %+v (queria 1 entrada de reversão)", rel.Aplicadas)
	}
	if a := rel.Aplicadas[0]; a.ConversaID != convDup || a.CardAtual != 8230490 || a.CardAntigo != 6621392 {
		t.Fatalf("trilha de reversão errada: %+v (queria convDup 8230490→6621392)", a)
	}
	if got := leadDe(t, db, convDup); got != 6621392 {
		t.Fatalf("convDup devia ter sido reapontada para 6621392, veio %d", got)
	}
	if got := leadDe(t, db, convOk); got != 6621392 {
		t.Fatalf("convOk (já correta) não podia mudar, veio %d", got)
	}
}

func mustExec(t *testing.T, db *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("seed (%s): %v", sql, err)
	}
}

func leadDe(t *testing.T, db *pgxpool.Pool, conv uuid.UUID) int64 {
	t.Helper()
	var v *int64
	if err := db.QueryRow(context.Background(), `SELECT external_lead_id FROM conversations WHERE id=$1`, conv).Scan(&v); err != nil {
		t.Fatalf("ler conversa: %v", err)
	}
	if v == nil {
		return 0
	}
	return *v
}
