package handlers

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestAvaliadorDeExpediente_SimulacaoComBanco cobre a regressão de ponta a
// ponta: uma conta com expediente até meia-noite (07:00–00:00, o caso real do
// cliente que travava toda cadência) precisa considerar aberto o dia inteiro a
// partir da abertura, e fechado só entre meia-noite e a abertura.
//
// Antes da correção, avaliadorDeExpediente tinha sua própria conversão
// (minutosDoDia) que lia "00:00" como minuto 0 em vez de fim de dia — a janela
// virava "minuto ≥ 420 E minuto < 0", impossível, e a função nunca considerava
// aberto. Este teste teria pego isso: com o bug, os dois primeiros casos abaixo
// dariam falso.
func TestAvaliadorDeExpediente_SimulacaoComBanco(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		t.Skip("defina VARREDURA_TEST_DB (Postgres com o schema v1) para rodar a simulação")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	// t.Cleanup roda depois dos defers da função — fechar o pool com defer
	// fecharia ANTES da limpeza abaixo tentar apagar as linhas de teste.
	// Registrar o Close por último (LIFO: roda primeiro o que foi registrado
	// por último) garante que a limpeza ainda encontra o pool aberto.
	t.Cleanup(func() { db.Close() })

	conta := uuid.New()
	t.Cleanup(func() {
		mustExec(t, db, `DELETE FROM ai_agents WHERE account_id=$1`, conta)
		mustExec(t, db, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Expediente','')`, conta)
	mustExec(t, db, `INSERT INTO ai_agents (account_id, business_start, business_end, timezone)
		VALUES ($1,'07:00','00:00','America/Sao_Paulo')`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, Log: log})
	aberto := motor.avaliadorDeExpediente(ctx, conta)

	sp, _ := time.LoadLocation("America/Sao_Paulo")
	em := func(hora int) time.Time { return time.Date(2026, 8, 20, hora, 30, 0, 0, sp) }

	casos := []struct {
		nota  string
		agora time.Time
		quer  bool
	}{
		{"final da tarde, dentro", em(18), true},
		{"perto da meia-noite, ainda dentro", em(23), true},
		{"madrugada, fechado", em(3), false},
		{"logo antes de abrir, fechado", em(6), false},
	}
	for _, c := range casos {
		if got := aberto(c.agora); got != c.quer {
			t.Errorf("%s: avaliadorDeExpediente(%s) = %v, queria %v", c.nota, c.agora.Format("15:04"), got, c.quer)
		}
	}

	// Rede de segurança: conta sem agente configurado considera sempre aberto —
	// melhor enviar o reengajamento do que travá-lo por falta de config.
	semAgente := motor.avaliadorDeExpediente(ctx, uuid.New())
	if !semAgente(em(3)) {
		t.Error("sem agente configurado devia considerar sempre aberto")
	}
}
