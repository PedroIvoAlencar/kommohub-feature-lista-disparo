package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// kommoCardFake simula o Kommo com DOIS cards do mesmo telefone — o antigo
// (6621392) e a cópia nova (8230490) — e grava ONDE cada escrita pousou.
type kommoCardFake struct {
	account.KommoClient
	moveuEm     int64
	preencheuEm int64
	tagEm       int64
}

func (f *kommoCardFake) BuscarContatos(context.Context, string, int) (account.Pagina[account.Contato], error) {
	return account.Pagina[account.Contato]{Itens: []account.Contato{{ExternoID: 55, Telefone: "+55 11 98888-7777"}}}, nil
}
func (f *kommoCardFake) LeadsDoContato(context.Context, int64) ([]account.Lead, error) {
	return []account.Lead{
		{ExternoID: 8230490, Criado: time.Unix(2000, 0)}, // a cópia (vinculada à conversa!)
		{ExternoID: 6621392, Criado: time.Unix(1000, 0)}, // o ORIGINAL
	}, nil
}
func (f *kommoCardFake) LeadPorID(_ context.Context, lead int64) (account.Lead, error) {
	// Etapa externa zero: o guard de retroceder não reconhece a etapa e deixa
	// mover — este teste é sobre ONDE a escrita pousa, não sobre o guard.
	// Sem este método o embed nulo de KommoClient estourava em pânico quando
	// acaoMoverCard passou a conferir a etapa REAL do card (f0827a3).
	return account.Lead{ExternoID: lead}, nil
}
func (f *kommoCardFake) MoverCard(_ context.Context, lead, _ int64) error {
	f.moveuEm = lead
	return nil
}
func (f *kommoCardFake) PreencherCampo(_ context.Context, lead, _ int64, _ any) error {
	f.preencheuEm = lead
	return nil
}
func (f *kommoCardFake) AdicionarTag(_ context.Context, lead int64, _ string) error {
	f.tagEm = lead
	return nil
}

// TestGarantiaCardMaisAntigo_SimulacaoComBanco é A garantia do motor de
// duplicatas: a conversa aponta para a CÓPIA (8230490), e mesmo assim TODA
// escrita — ação de automação e ferramenta do agente — pousa no card mais
// antigo do telefone (6621392). Se alguém quebrar o cardAlvo, este teste grita.
func TestGarantiaCardMaisAntigo_SimulacaoComBanco(t *testing.T) {
	url := os.Getenv("VARREDURA_TEST_DB")
	if url == "" {
		t.Skip("defina VARREDURA_TEST_DB (Postgres com o schema v1) para rodar a simulação")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	t.Cleanup(db.Close)

	conta := uuid.New()
	convID := uuid.New()
	funilID := uuid.New()
	etapaID := uuid.New()
	campoID := uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM ai_agents WHERE account_id=$1`,
			`DELETE FROM custom_field_values WHERE account_id=$1`,
			`DELETE FROM custom_fields WHERE account_id=$1`,
			`DELETE FROM pipeline_stages WHERE id=$2`,
			`DELETE FROM pipelines WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta, etapaID)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Garantia','garantia-'||$2)`, conta, conta.String()[:8])
	// A conversa está VINCULADA À CÓPIA — o cenário exato das duplicatas.
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'Lead','5511988887777',8230490)`, convID, conta)
	mustExec(t, db, `INSERT INTO pipelines (id, account_id, name) VALUES ($1,$2,'Vendas')`, funilID, conta)
	mustExec(t, db, `INSERT INTO pipeline_stages (id, pipeline_id, account_id, name, external_id, sort) VALUES ($1,$2,$3,'Fechamento',777,0)`, etapaID, funilID, conta)
	mustExec(t, db, `INSERT INTO custom_fields (id, account_id, external_id, entity, name, field_type) VALUES ($1,$2,888,'lead','Orçamento','text')`, campoID, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, Log: log})
	conv := buscarConv(t, db, convID)
	fake := &kommoCardFake{}

	// 1) Ação de automação mover_card.
	var ac gen.AutomationAction
	_ = json.Unmarshal([]byte(`{"type":"mover_card","stage_id":"`+etapaID.String()+`"}`), &ac)
	if res, ok := motor.executarAcao(ctx, conta, conv, fake, ac); !ok {
		t.Fatalf("mover_card falhou: %s", res)
	}
	if fake.moveuEm != 6621392 {
		t.Errorf("automação moveu o card %d — tinha que ser o ANTIGO 6621392", fake.moveuEm)
	}

	// 2) Ação de automação preencher_campo. Desde o CRM nativo o destino é
	// decidido pelo CAMPO dentro de gravarCampoNaFicha — que monta o cliente do
	// Kommo pelas credenciais da conta (o fake injetado não chega lá; sem
	// credencial, grava só a ficha local). O cardAlvo do caminho Kommo vive em
	// crm_nativo.go:87; aqui o que se garante é a gravação local da ficha.
	_ = json.Unmarshal([]byte(`{"type":"preencher_campo","field_id":"`+campoID.String()+`","value":"R$ 5.000"}`), &ac)
	if res, ok := motor.executarAcao(ctx, conta, conv, fake, ac); !ok {
		t.Fatalf("preencher_campo falhou: %s", res)
	}
	var valorLocal string
	if err := db.QueryRow(ctx, `SELECT value FROM custom_field_values WHERE account_id=$1 AND conversation_id=$2 AND field_id=$3`,
		conta, convID, campoID).Scan(&valorLocal); err != nil || valorLocal != "R$ 5.000" {
		t.Errorf("ficha local devia ter o valor (valor=%q err=%v)", valorLocal, err)
	}

	// 3) Ferramenta do agente (o LLM pedindo pra mover). ferramentaMoverCard só
	// move etapa LIBERADA no agente — sem esta linha, BuscarAgenteV1 dá
	// pgx.ErrNoRows e a ferramenta barra tudo com "agente não configurado".
	tools, _ := json.Marshal([]map[string]any{
		{"name": "mover_card", "enabled": true, "allowed_stages": []map[string]any{
			{"stage_id": etapaID.String()},
		}},
	})
	mustExec(t, db, `INSERT INTO ai_agents (account_id, tools) VALUES ($1,$2)`, conta, tools)

	fake.moveuEm = 0
	resultado := motor.executarFerramentaAgente(ctx, conta, conv, fake, agent.Chamada{ID: "c1", Ferramenta: "mover_card", Argumentos: json.RawMessage(`{"stage_id":"` + etapaID.String() + `"}`)})
	if fake.moveuEm != 6621392 {
		t.Errorf("ferramenta do agente moveu o card %d (%s) — tinha que ser o ANTIGO 6621392", fake.moveuEm, resultado)
	}
}
