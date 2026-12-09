package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/api/gen"
)

func TestEventosDoKommo_FormAchatado(t *testing.T) {
	// A forma REAL do webhook do Kommo: form-encoded com chaves de colchete,
	// valores string, entregues como chaves literais pelo binding.
	payload := gen.WebhookPayload{
		"leads[status][0][id]":            "8230490",
		"leads[status][0][status_id]":     "142",
		"leads[status][0][pipeline_id]":   "77",
		"leads[status][0][old_status_id]": "141",
		"account[subdomain]":              "empresa",
	}

	evs := eventosDoKommo(payload)
	if len(evs) != 1 {
		t.Fatalf("eventos = %d, queria 1", len(evs))
	}
	ev := evs[0]
	if ev.Gatilho != gen.TriggerTypeEtapaAlterada || ev.LeadExternoID != 8230490 {
		t.Errorf("gatilho/lead = %s/%d, queria etapa_alterada/8230490", ev.Gatilho, ev.LeadExternoID)
	}
	if ev.EtapaExterna == nil || *ev.EtapaExterna != 142 {
		t.Errorf("etapa = %v, queria 142", ev.EtapaExterna)
	}
	if ev.EtapaAnterior == nil || *ev.EtapaAnterior != 141 {
		t.Errorf("etapa anterior = %v, queria 141", ev.EtapaAnterior)
	}
	if ev.FunilExterno == nil || *ev.FunilExterno != 77 {
		t.Errorf("funil = %v, queria 77", ev.FunilExterno)
	}
}

func TestEventosDoKommo_JSONAninhado(t *testing.T) {
	// A forma da dupla entrega/testes: JSON aninhado, números como float64.
	corpo := []byte(`{"leads":{"add":[{"id":123,"status_id":10,"pipeline_id":7}]}}`)
	var payload gen.WebhookPayload
	if err := json.Unmarshal(corpo, &payload); err != nil {
		t.Fatal(err)
	}

	evs := eventosDoKommo(payload)
	if len(evs) != 1 {
		t.Fatalf("eventos = %d, queria 1", len(evs))
	}
	if evs[0].Gatilho != gen.TriggerTypeLeadCriado || evs[0].LeadExternoID != 123 {
		t.Errorf("gatilho/lead = %s/%d, queria lead_criado/123", evs[0].Gatilho, evs[0].LeadExternoID)
	}
}

func TestEventosDoKommo_SemLeadsNaoInventa(t *testing.T) {
	if evs := eventosDoKommo(gen.WebhookPayload{"contacts[add][0][id]": "5"}); len(evs) != 0 {
		t.Fatalf("payload sem leads produziu %d eventos", len(evs))
	}
}

// TestPonteKommo_SimulacaoComBanco fecha o laço evento→motor: um status_lead do
// Kommo encontra a conversa pelo card, dispara a regra de etapa_alterada e a
// ação toggle_agente pausa a conversa — com o run registrado no histórico.
// Roda só com VARREDURA_TEST_DB (Postgres com o schema v1).
func TestPonteKommo_SimulacaoComBanco(t *testing.T) {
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
	convID := uuid.New()
	regraID := uuid.New()
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DELETE FROM automation_runs WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM automation_rules WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM pipeline_stages WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM pipelines WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Ponte','')`, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id, funnel, stage) VALUES ($1,$2,'Lead da Ponte','5511977776666',8230490,'Vendas','Entrada')`, convID, conta)
	// O espelho local do funil, para o evento poder traduzir o status_id 142 em
	// nomes — é a propagação que mantém conversations.funnel/stage em dia.
	funilID := uuid.New()
	mustExec(t, db, `INSERT INTO pipelines (id, account_id, external_id, name) VALUES ($1,$2,77,'Vendas')`, funilID, conta)
	mustExec(t, db, `INSERT INTO pipeline_stages (account_id, pipeline_id, external_id, name, sort) VALUES ($1,$2,142,'Proposta',30)`, conta, funilID)
	mustExec(t, db, `INSERT INTO automation_rules (id, account_id, name, trigger_type, conditions, actions)
		VALUES ($1,$2,'pausa ao mudar de etapa','etapa_alterada','[]','[{"type":"toggle_agente","enabled":false}]')`, regraID, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, Log: log})

	payload := gen.WebhookPayload{
		"leads[status][0][id]":        "8230490",
		"leads[status][0][status_id]": "142",
	}
	n, err := motor.ProcessarEventoKommo(ctx, conta, payload)
	if err != nil {
		t.Fatalf("ponte: %v", err)
	}
	if n != 1 {
		t.Fatalf("processados = %d, queria 1", n)
	}

	var pausada bool
	var funil, etapa string
	if err := db.QueryRow(ctx, `SELECT paused, funnel, stage FROM conversations WHERE id=$1`, convID).Scan(&pausada, &funil, &etapa); err != nil {
		t.Fatalf("ler conversa: %v", err)
	}
	if !pausada {
		t.Error("a ação toggle_agente devia ter pausado a conversa")
	}
	// A etapa do evento tem de chegar ao espelho local: era o elo que faltava —
	// o evento disparava as automações mas conversations.funnel/stage ficava
	// para trás, e condição de etapa passava a casar errado.
	if funil != "Vendas" || etapa != "Proposta" {
		t.Errorf("funil/etapa = %q/%q, queria \"Vendas\"/\"Proposta\" (propagação do status_lead)", funil, etapa)
	}
	if got := contar(t, db, `SELECT count(*) FROM automation_runs WHERE account_id=$1 AND rule_id=$2`, conta, regraID); got != 1 {
		t.Errorf("runs registrados = %d, queria 1", got)
	}
	if got := contar(t, db, `SELECT exec_count FROM automation_rules WHERE id=$1`, regraID); got != 1 {
		t.Errorf("exec_count = %d, queria 1", got)
	}

	// Lead sem conversa: o evento passa em silêncio, sem erro e sem run.
	n, err = motor.ProcessarEventoKommo(ctx, conta, gen.WebhookPayload{"leads[status][0][id]": "999999"})
	if err != nil || n != 0 {
		t.Fatalf("lead sem conversa: n=%d err=%v, queria 0/nil", n, err)
	}
}
