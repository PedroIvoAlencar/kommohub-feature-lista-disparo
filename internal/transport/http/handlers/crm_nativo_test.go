package handlers

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// O circuito do CRM nativo contra o schema real: conversa nasce, é movida com
// as travas (avança sim, retrocede não), a IA grava campo local e a ficha
// devolve tudo. Roda só com VARREDURA_TEST_DB (Postgres com o schema v1).
func TestCrmNativoComBanco(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		t.Skip("defina VARREDURA_TEST_DB (Postgres com o schema v1) para rodar")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()

	conta := uuid.New()
	convID := uuid.New()
	funilID := uuid.New()
	campoID := uuid.New()
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DELETE FROM custom_field_values WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM custom_fields WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM pipeline_stages WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM pipelines WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'CRM Nativo','')`, conta)
	mustExec(t, db, `INSERT INTO pipelines (id, account_id, name, sort) VALUES ($1,$2,'Vendas',0)`, funilID, conta)
	etapas := map[string]uuid.UUID{}
	for i, nome := range []string{"Entrada", "Negociação", "Fechado"} {
		id := uuid.New()
		etapas[nome] = id
		mustExec(t, db, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, sort) VALUES ($1,$2,$3,$4,$5)`,
			id, conta, funilID, nome, int32(i*10))
	}
	mustExec(t, db, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, ai_fill_enabled, ai_fill_instruction)
		VALUES ($1,$2,'lead','Cidade','text',true,'cidade do lead')`, campoID, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage)
		VALUES ($1,$2,'Lead Solo','5583999990000','Vendas','Entrada')`, convID, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NovoServidor(Deps{Pool: db, Log: log})
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: convID, AccountID: conta})
	if err != nil {
		t.Fatalf("buscar conversa: %v", err)
	}

	// A primeira etapa da conta é onde a conversa solo nasce.
	if prim, err := s.q().PrimeiraEtapaDaContaV1(ctx, conta); err != nil || prim.Funil != "Vendas" || prim.Etapa != "Entrada" {
		t.Fatalf("primeira etapa = %+v err=%v, queria Vendas/Entrada", prim, err)
	}

	// Avançar pode.
	if msg, ok := s.moverConversaLocal(ctx, conta, conv, etapas["Negociação"], false, movidoPelaIA); !ok {
		t.Fatalf("avançar devia poder: %s", msg)
	}
	conv, _ = s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: convID, AccountID: conta})
	if conv.Stage != "Negociação" {
		t.Fatalf("stage = %q, queria Negociação", conv.Stage)
	}

	// Retroceder é vedado para IA/automação…
	if msg, ok := s.moverConversaLocal(ctx, conta, conv, etapas["Entrada"], false, movidoPelaIA); ok {
		t.Fatalf("retroceder devia ser recusado, veio ok: %s", msg)
	}
	// …e permitido para gente.
	if msg, ok := s.moverConversaLocal(ctx, conta, conv, etapas["Entrada"], true, movidoPelaEquipe(uuid.Nil)); !ok {
		t.Fatalf("humano devia poder voltar: %s", msg)
	}

	// A IA grava o campo local; a ficha devolve com autoria.
	campo, err := s.q().BuscarCampoV1(ctx, dbv1.BuscarCampoV1Params{ID: campoID, AccountID: conta})
	if err != nil {
		t.Fatal(err)
	}
	if msg, ok := s.gravarCampoNaFicha(ctx, conta, conv, campo, "Cabedelo", "ai"); !ok {
		t.Fatalf("gravar campo local: %s", msg)
	}
	ficha := s.fichaDaConversa(ctx, conta, convID)
	if len(ficha) != 1 || !ficha[0].Filled || ficha[0].Value == nil || *ficha[0].Value != "Cabedelo" {
		t.Fatalf("ficha = %+v, queria Cidade=Cabedelo preenchida", ficha)
	}
	if ficha[0].FilledBy == nil || string(*ficha[0].FilledBy) != "ai" {
		t.Errorf("filled_by = %v, queria ai", ficha[0].FilledBy)
	}

	// O plano da reavaliação respeita o valor local já preenchido.
	plano := []campoPreenchido{{Campo: campo, Nome: campo.Name, Bruto: "Outra Cidade"}}
	filtrado, preservados := s.planoRespeitandoOPreenchido(ctx, nil, 0, conv, plano)
	if len(filtrado) != 0 || preservados != 1 {
		t.Errorf("valor local preenchido devia ser preservado: filtrado=%v preservados=%d", filtrado, preservados)
	}

	// Valor vazio limpa.
	if msg, ok := s.gravarCampoNaFicha(ctx, conta, conv, campo, "  ", "human"); !ok || !strings.Contains(msg, "limpo") {
		t.Fatalf("limpar: ok=%v msg=%s", ok, msg)
	}
	if ficha := s.fichaDaConversa(ctx, conta, convID); ficha[0].Filled {
		t.Error("campo devia estar limpo")
	}
}
