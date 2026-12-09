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

// A garantia estrutural anti-duplicata: regra de tempo perigosa não nasce sem
// condição, e o motor não re-dispara nem re-fala na mesma conversa dentro do
// cooldown — não importa a regra, o gatilho ou a cadência.

func TestValidarAntiDuplicataBarraRegraDeTempoSemCondicao(t *testing.T) {
	acaoMsg := acaoDeTeste(t, `{"type":"enviar_mensagem","text":"oi"}`)
	acaoNotifica := acaoDeTeste(t, `{"type":"notificar_equipe","message":"x"}`)

	// A regra do incidente de 25/08: tempo + movimento/mensagem + zero condição.
	if err := validarAntiDuplicata(gen.TriggerTypeSemResposta, nil, []gen.AutomationAction{acaoMsg}); err == nil {
		t.Error("sem_resposta com mensagem e sem condição devia ser barrada")
	}
	// Com condição, passa.
	cond := []gen.AutomationCondition{{}}
	if err := validarAntiDuplicata(gen.TriggerTypeSemResposta, cond, []gen.AutomationAction{acaoMsg}); err != nil {
		t.Errorf("com condição devia passar: %v", err)
	}
	// Ação inofensiva (notificar equipe) passa mesmo sem condição.
	if err := validarAntiDuplicata(gen.TriggerTypePeriodico, nil, []gen.AutomationAction{acaoNotifica}); err != nil {
		t.Errorf("notificar_equipe sem condição devia passar: %v", err)
	}
	// Gatilho de evento nunca é barrado por aqui.
	if err := validarAntiDuplicata(gen.TriggerTypeMensagemRecebida, nil, []gen.AutomationAction{acaoMsg}); err != nil {
		t.Errorf("gatilho de evento devia passar: %v", err)
	}
}

func acaoDeTeste(t *testing.T, corpo string) gen.AutomationAction {
	t.Helper()
	var ac gen.AutomationAction
	if err := json.Unmarshal([]byte(corpo), &ac); err != nil {
		t.Fatalf("ação de teste ilegível: %v", err)
	}
	return ac
}

// TestAntiDuplicataDoEvento_SimulacaoComBanco: a MESMA regra de evento com ação
// de mensagem não dispara duas vezes na mesma conversa dentro do cooldown — é o
// freio estrutural contra rajada/eco/reentrega, para QUALQUER regra criada.
func TestAntiDuplicataDoEvento_SimulacaoComBanco(t *testing.T) {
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
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM automation_dispatches WHERE account_id=$1`,
			`DELETE FROM automation_runs WHERE account_id=$1`,
			`DELETE FROM automation_rules WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim AntiDup','')`, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lead','5511900000001')`, convID, conta)
	mustExec(t, db, `INSERT INTO automation_rules (account_id, name, trigger_type, conditions, actions)
		VALUES ($1,'responde entrada','mensagem_recebida','[]','[{"type":"enviar_mensagem","text":"olá!"}]')`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, Log: log})
	conv := buscarConv(t, db, convID)

	// 1º evento: a regra dispara (a ação falha sem WhatsApp configurado, mas o
	// DISPARO é registrado no razão — é ele que arma o freio).
	n1, err := motor.AvaliarAutomacoes(ctx, conta, gen.TriggerTypeMensagemRecebida, conv, contextoAutomacao{})
	if err != nil || n1 != 1 {
		t.Fatalf("primeiro evento: disparos=%d err=%v, queria 1", n1, err)
	}
	// 2º evento em seguida: mesmo gatilho, mesma conversa — o cooldown segura.
	n2, err := motor.AvaliarAutomacoes(ctx, conta, gen.TriggerTypeMensagemRecebida, conv, contextoAutomacao{})
	if err != nil || n2 != 0 {
		t.Fatalf("segundo evento: disparos=%d err=%v, queria 0 (cooldown por conversa)", n2, err)
	}

	// E o razão sustenta o cooldown GLOBAL de fala: um disparo com mensagem
	// enviada trava mensagemAutomaticaRecente para QUALQUER origem.
	mustExec(t, db, `INSERT INTO automation_dispatches (account_id, conversation_id, kind, message_sent) VALUES ($1,$2,'cadencia',true)`, conta, convID)
	if !motor.mensagemAutomaticaRecente(ctx, conta, convID) {
		t.Error("mensagem automática recente devia travar o cooldown global")
	}
	outra := uuid.New()
	if motor.mensagemAutomaticaRecente(ctx, conta, outra) {
		t.Error("conversa sem mensagem automática não devia estar em cooldown")
	}
}
