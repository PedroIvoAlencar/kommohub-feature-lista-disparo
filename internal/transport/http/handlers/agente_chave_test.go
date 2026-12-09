package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// TestChaveDaPlataformaAtendeContaSemChave_SimulacaoComBanco: a conta que não
// tem chave própria usa a da plataforma.
//
// É a promessa que o painel já fazia ("origem: global") e que o código nunca
// cumpriu: OPENAI_API_KEY era declarada na config e não era lida. O efeito foi
// um cliente inteiro mudo — conta criada pelo assistente não tem chave, o turno
// abortava em ErrSemChave, e esse era justamente o erro que o log suprimia.
func TestChaveDaPlataformaAtendeContaSemChave_SimulacaoComBanco(t *testing.T) {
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
		_, _ = db.Exec(ctx, `DELETE FROM credentials WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Chave','')`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Sem chave da conta e sem chave da plataforma: ErrSemChave, como sempre foi.
	semNada := NovoServidor(Deps{Pool: db, Log: log})
	if _, _, err := semNada.chaveOpenAI(ctx, conta); !errors.Is(err, agent.ErrSemChave) {
		t.Errorf("sem nenhuma chave, queria ErrSemChave; veio %v", err)
	}

	// Com a chave da plataforma: a conta passa a atender, e quem chama fica
	// sabendo que o consumo vai na conta da agência.
	comGlobal := NovoServidor(Deps{Pool: db, Log: log, ChaveOpenAIPlataforma: "sk-da-plataforma"})
	chave, daPlataforma, err := comGlobal.chaveOpenAI(ctx, conta)
	if err != nil {
		t.Fatalf("com chave da plataforma não devia dar erro: %v", err)
	}
	if chave != "sk-da-plataforma" {
		t.Errorf("chave = %q, queria a da plataforma", chave)
	}
	if !daPlataforma {
		t.Error("a origem precisa dizer que é da plataforma — é o que vira cobrança para a agência")
	}
}
