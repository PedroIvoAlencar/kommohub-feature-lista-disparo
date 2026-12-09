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

// acaoAtribuir monta a ação do contrato como ela chega do painel.
func acaoAtribuir(t *testing.T, corpo map[string]any) gen.AutomationAction {
	t.Helper()
	corpo["type"] = "atribuir_responsavel"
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

// TestRegraDirecionaParaMembroSemKommo_SimulacaoComBanco: a automação consegue
// mandar o lead para UMA pessoa escolhida numa conta que não tem CRM.
//
// Antes, atribuir_responsavel só falava com o Kommo — id inteiro de usuário do
// CRM e escrita no card. Em conta solo ela respondia "Kommo não configurado
// nesta conta" e parava ali: dava para fazer rodízio, mas não para dizer "estes
// leads são da Karol".
func TestRegraDirecionaParaMembroSemKommo_SimulacaoComBanco(t *testing.T) {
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
	karol, viewer := uuid.New(), uuid.New()
	convID := uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM account_members WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
		_, _ = db.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{karol, viewer})
	})

	// Conta SEM Kommo: subdomínio vazio é o modo solo.
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Regra Solo','')`, conta)
	criar := func(id uuid.UUID, nome, papel string) {
		mustExec(t, db, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,$3,'x')`,
			id, nome+"-"+id.String()[:8]+"@exemplo.com", nome)
		mustExec(t, db, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,$3)`, conta, id, papel)
	}
	criar(karol, "Karol", "operator")
	criar(viewer, "Vera", "viewer") // só lê: nunca recebe lead
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lead','5583911110000')`,
		convID, conta)

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	conv := buscarConv(t, db, convID)

	// kc nil = conta sem Kommo. É o cenário inteiro deste teste.
	res, ok := motor.executarAcao(ctx, conta, conv, nil,
		acaoAtribuir(t, map[string]any{"assignee_user_id": karol.String()}))
	if !ok {
		t.Fatalf("a regra devia direcionar sem Kommo; veio %q", res)
	}

	var dono uuid.UUID
	if err := db.QueryRow(ctx, `SELECT assignee_user_id FROM conversations WHERE id=$1`, convID).Scan(&dono); err != nil {
		t.Fatalf("ler responsável: %v", err)
	}
	if dono != karol {
		t.Errorf("o lead ficou com %s, queria a Karol (%s)", dono, karol)
	}
}

// TestRegraRecusaQuemNaoAtende_SimulacaoComBanco: viewer não recebe lead, nem
// quando a regra pede por nome. Lead com dono que não atende é lead invisível.
func TestRegraRecusaQuemNaoAtende_SimulacaoComBanco(t *testing.T) {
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
	vera := uuid.New()
	convID := uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM account_members WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
		_, _ = db.Exec(ctx, `DELETE FROM users WHERE id=$1`, vera)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Regra Viewer','')`, conta)
	mustExec(t, db, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Vera','x')`,
		vera, "vera-"+vera.String()[:8]+"@exemplo.com")
	mustExec(t, db, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'viewer')`, conta, vera)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lead','5583911110001')`,
		convID, conta)

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	conv := buscarConv(t, db, convID)

	res, ok := motor.executarAcao(ctx, conta, conv, nil,
		acaoAtribuir(t, map[string]any{"assignee_user_id": vera.String()}))
	if ok {
		t.Errorf("viewer não recebe lead; a regra devia falhar, veio %q", res)
	}

	var dono *uuid.UUID
	if err := db.QueryRow(ctx, `SELECT assignee_user_id FROM conversations WHERE id=$1`, convID).Scan(&dono); err != nil {
		t.Fatalf("ler responsável: %v", err)
	}
	if dono != nil {
		t.Errorf("a conversa ficou com dono (%s) mesmo com a regra recusada", dono)
	}
}

// TestRegraSemPessoaEscolhidaSemKommo: regra salva sem escolher ninguém explica
// o que fazer em vez de dizer só "Kommo não configurado" — que mandaria o
// cliente procurar o problema no lugar errado.
func TestRegraSemPessoaEscolhidaSemKommo(t *testing.T) {
	motor := NovoServidor(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	res, ok := motor.executarAcao(context.Background(), uuid.New(),
		dbv1.Conversation{ID: uuid.New()}, nil, acaoAtribuir(t, map[string]any{}))
	if ok {
		t.Fatal("sem ninguém escolhido a ação não pode sair bem-sucedida")
	}
	if !strings.Contains(res, "membro da conta") {
		t.Errorf("a mensagem devia orientar a escolher um membro da conta; veio %q", res)
	}
}
