package handlers

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// TestItensNoMoldeContaOQueVaiSerCopiado: a contagem é o que separa "copiei 172
// campos" de "copiei nenhum".
//
// A tela dizia "1 blocos copiados" nos dois casos, e foi por isso que catorze
// replicações de um molde vazio passaram por sucesso.
func TestItensNoMoldeContaOQueVaiSerCopiado(t *testing.T) {
	vazio := &moldeConfig{}
	cheio := &moldeConfig{
		campos:     make([]dbv1.CustomField, 172),
		automacoes: make([]dbv1.AutomationRule, 3),
		agente:     &dbv1.AiAgent{},
	}

	casos := []struct {
		parte   gen.ReplicatePart
		cfg     *moldeConfig
		querido int
	}{
		{gen.ReplicatePartCampos, cheio, 172},
		{gen.ReplicatePartCampos, vazio, 0},
		{gen.ReplicatePartAutomacoes, cheio, 3},
		{gen.ReplicatePartAutomacoes, vazio, 0},
		// Agente e auditoria são blocos de UM item: dizer "0 copiados" para um
		// prompt que foi copiado seria mentira na direção oposta.
		{gen.ReplicatePartAgente, cheio, 1},
		{gen.ReplicatePartAgente, vazio, 0},
		{gen.ReplicatePartAuditoria, vazio, 0},
	}
	for _, c := range casos {
		if got := itensNoMolde(c.parte, c.cfg); got != c.querido {
			t.Errorf("itensNoMolde(%s) = %d, queria %d", c.parte, got, c.querido)
		}
	}

	comDiretrizes := &moldeConfig{temDiretrizes: true}
	if got := itensNoMolde(gen.ReplicatePartAuditoria, comDiretrizes); got != 1 {
		t.Errorf("auditoria presente = %d, queria 1", got)
	}
}

// TestMoldeVazioComSobrescreverNaoApagaODestino_SimulacaoComBanco é o incidente
// inteiro num teste.
//
// Uma conta recém-criada (zero campos) foi usada como molde catorze vezes, com
// "Sobrescrever" ligado. Cada execução apagava os campos do destino, copiava
// nada, e reportava sucesso. Uma conta de cliente chegou a ficar com zero campos.
func TestMoldeVazioComSobrescreverNaoApagaODestino_SimulacaoComBanco(t *testing.T) {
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

	molde, destino := uuid.New(), uuid.New()
	t.Cleanup(func() {
		for _, c := range []uuid.UUID{molde, destino} {
			_, _ = db.Exec(ctx, `DELETE FROM custom_fields WHERE account_id=$1`, c)
			_, _ = db.Exec(ctx, `DELETE FROM account_members WHERE account_id=$1`, c)
			_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, c)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Molde Vazio','')`, molde)
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Destino Com Campos','')`, destino)
	// O destino tem configuração de verdade — é o que não pode sumir.
	for _, nome := range []string{"Origem do lead", "Procedimento", "Convênio"} {
		mustExec(t, db, `INSERT INTO custom_fields (account_id, entity, name, field_type) VALUES ($1,'lead',$2,'text')`,
			destino, nome)
	}

	motor := NovoServidor(Deps{Pool: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	cfg, err := motor.lerMolde(ctx, molde, []gen.ReplicatePart{gen.ReplicatePartCampos})
	if err != nil {
		t.Fatalf("ler molde: %v", err)
	}

	var detalhes []gen.ReplicatePartResult
	var aplicadas []gen.ReplicatePart
	if err := postgres.InTenantTx(ctx, db, destino, func(tx pgx.Tx) error {
		var err error
		detalhes, aplicadas, err = aplicarPartes(ctx, dbv1.New(tx), destino,
			[]gen.ReplicatePart{gen.ReplicatePartCampos}, true, cfg)
		return err
	}); err != nil {
		t.Fatalf("aplicar partes: %v", err)
	}

	var restantes int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM custom_fields WHERE account_id=$1`, destino).Scan(&restantes); err != nil {
		t.Fatalf("contar campos do destino: %v", err)
	}
	if restantes != 3 {
		t.Fatalf("o destino ficou com %d campos; molde vazio não pode apagar os 3 que existiam", restantes)
	}

	// E o resultado precisa DIZER que pulou, senão o silêncio continua.
	if len(detalhes) != 1 {
		t.Fatalf("o resultado devia detalhar o bloco; veio %+v", detalhes)
	}
	d := detalhes[0]
	if d.Items != 0 {
		t.Errorf("itens = %d, queria 0", d.Items)
	}
	if d.SkippedReason == nil || *d.SkippedReason == "" {
		t.Error("o bloco pulado precisa dizer por quê")
	}
	for _, p := range aplicadas {
		if p == gen.ReplicatePartCampos {
			t.Error("bloco pulado não pode aparecer como aplicado")
		}
	}
}
