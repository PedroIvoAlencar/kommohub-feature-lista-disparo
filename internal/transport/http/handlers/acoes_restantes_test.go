package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

func TestValidarURLWebhookExterno(t *testing.T) {
	casos := []struct {
		nota string
		url  string
		ok   bool
	}{
		{"https público passa", "https://8.8.8.8/hook", true},
		{"http é recusado", "http://exemplo.com/hook", false},
		{"loopback é recusado", "https://127.0.0.1/hook", false},
		{"privado é recusado", "https://10.0.0.5/hook", false},
		{"link-local (metadata da nuvem) é recusado", "https://169.254.169.254/latest", false},
		{"sem host é recusado", "https:///hook", false},
		{"ilegível é recusado", "://x", false},
	}
	for _, c := range casos {
		err := validarURLWebhookExterno(c.url)
		if (err == nil) != c.ok {
			t.Errorf("%s: validarURLWebhookExterno(%q) err=%v, queria ok=%v", c.nota, c.url, err, c.ok)
		}
	}
}

func TestJSONDaResposta(t *testing.T) {
	casos := []struct{ entrada, quer string }{
		{`{"campos":{}}`, `{"campos":{}}`},
		{"```json\n{\"campos\":{}}\n```", `{"campos":{}}`},
		{`claro! segue: {"a":1} espero ter ajudado`, `{"a":1}`},
		{`sem json nenhum`, `sem json nenhum`},
	}
	for _, c := range casos {
		if got := jsonDaResposta(c.entrada); got != c.quer {
			t.Errorf("jsonDaResposta(%q) = %q, queria %q", c.entrada, got, c.quer)
		}
	}
}

// kommoEtapaFake registra o MoverCard para o teste da aplicação de etapa.
type kommoEtapaFake struct {
	account.KommoClient
	moveuPara int64
}

func (f *kommoEtapaFake) MoverCard(_ context.Context, _, etapaExternaID int64) error {
	f.moveuPara = etapaExternaID
	return nil
}

func TestAplicarEtapaExtraida(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NovoServidor(Deps{Log: log})
	externa := int64(555)
	etapaID := uuid.New()
	linhas := []etapaLiberada{{ID: etapaID, Nome: "Negociação", ExternalID: &externa}}

	conv := dbv1.Conversation{Stage: "Proposta"}
	fake := &kommoEtapaFake{}

	// Etapa proposta ilegível: mantém.
	if got := s.aplicarEtapaExtraida(context.Background(), conv, fake, 10, nil, "não-é-uuid", nil); got != "etapa mantida" {
		t.Errorf("etapa ilegível: %q", got)
	}
	// Etapa válida e diferente: move para o external_id certo.
	if got := s.aplicarEtapaExtraida(context.Background(), conv, fake, 10, linhas, etapaID.String(), nil); got != `card movido para "Negociação"` {
		t.Errorf("mover: %q", got)
	}
	if fake.moveuPara != 555 {
		t.Errorf("moveu para %d, queria 555", fake.moveuPara)
	}
	// Mesma etapa da conversa: não move.
	conv.Stage = "Negociação"
	fake.moveuPara = 0
	if got := s.aplicarEtapaExtraida(context.Background(), conv, fake, 10, linhas, etapaID.String(), nil); got != "etapa mantida" {
		t.Errorf("mesma etapa: %q", got)
	}
	if fake.moveuPara != 0 {
		t.Error("não podia mover para a mesma etapa")
	}
}

// TestAplicarEtapaExtraida_NaoTrocaDeFunil e TestAplicarEtapaExtraida_NaoRetrocede
// cobrem as duas travas que faltavam: a reavaliação diária não pode arrastar o
// card para outro funil (foi o que aconteceu com o Marcio Santos — uma etapa
// liberada por engano no funil de testes) nem devolvê-lo a uma etapa anterior
// à atual (a mesma reclamação: "voltando muitos de etapa").
func TestAplicarEtapaExtraida_NaoTrocaDeFunil(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NovoServidor(Deps{Log: log})
	externa := int64(999)
	etapaID := uuid.New()
	// A etapa liberada é do funil "teste"; o card está no funil "Terra Nobre".
	linhas := []etapaLiberada{{ID: etapaID, Nome: "Contato inicial", FunilNome: "teste", ExternalID: &externa}}
	conv := dbv1.Conversation{Funnel: "Terra Nobre", Stage: "Incoming leads"}
	fake := &kommoEtapaFake{}

	got := s.aplicarEtapaExtraida(context.Background(), conv, fake, 10, linhas, etapaID.String(), nil)
	if fake.moveuPara != 0 {
		t.Fatalf("moveu o card para %d — devia ter recusado por ser de outro funil (%q)", fake.moveuPara, got)
	}
	if !strings.Contains(got, "outro funil") && !strings.Contains(got, "mesmo funil") {
		t.Errorf("resultado não explica a recusa por funil: %q", got)
	}
}

func TestAplicarEtapaExtraida_NaoRetrocede(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NovoServidor(Deps{Log: log})
	externa := int64(777)
	etapaID := uuid.New()
	// A etapa proposta (sort 1) é ANTERIOR à etapa atual (sort 5).
	linhas := []etapaLiberada{{ID: etapaID, Nome: "Contato inicial", FunilNome: "Terra Nobre", Sort: 1, ExternalID: &externa}}
	conv := dbv1.Conversation{Funnel: "Terra Nobre", Stage: "Follow triagem"}
	fake := &kommoEtapaFake{}
	atualSort := int32(5)

	got := s.aplicarEtapaExtraida(context.Background(), conv, fake, 10, linhas, etapaID.String(), &atualSort)
	if fake.moveuPara != 0 {
		t.Fatalf("moveu o card para %d — devia ter recusado por retroceder etapa (%q)", fake.moveuPara, got)
	}
	if !strings.Contains(got, "retrocede") && !strings.Contains(got, "anterior") {
		t.Errorf("resultado não explica a recusa por retrocesso: %q", got)
	}

	// Sem saber o sort atual (nil), a trava de retrocesso não se aplica — o
	// resto do enforcement (funil, sincronização) continua valendo.
	got = s.aplicarEtapaExtraida(context.Background(), conv, fake, 10, linhas, etapaID.String(), nil)
	if fake.moveuPara != 777 {
		t.Fatalf("sort atual desconhecido devia deixar mover; moveuPara=%d (%q)", fake.moveuPara, got)
	}
}

// TestAcoesRestantes_SimulacaoComBanco cobre as ações novas contra o schema v1:
// iniciar cadência (idempotente, primeira espera respeitada), parar cadência,
// notificar equipe — e o gatilho mensagem_enviada disparando pela ingestão de
// uma mensagem nossa (enviada pelo celular).
func TestAcoesRestantes_SimulacaoComBanco(t *testing.T) {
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
	cadID := uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM automation_runs WHERE account_id=$1`,
			`DELETE FROM automation_rules WHERE account_id=$1`,
			`DELETE FROM followup_enrollments WHERE account_id=$1`,
			`DELETE FROM followup_steps WHERE cadence_id IN (SELECT id FROM followup_cadences WHERE account_id=$1)`,
			`DELETE FROM followup_cadences WHERE account_id=$1`,
			`DELETE FROM notifications WHERE account_id=$1`,
			`DELETE FROM messages WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM webhook_events WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Ações','')`, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lead Ações','5511966665555')`, convID, conta)
	mustExec(t, db, `INSERT INTO followup_cadences (id, account_id, name) VALUES ($1,$2,'Reengajar')`, cadID, conta)
	mustExec(t, db, `INSERT INTO followup_steps (cadence_id, sort, wait_minutes, message_template) VALUES ($1,0,60,'oi, tudo bem?')`, cadID)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, WhatsApp: uazapi.New(log), Log: log})

	var conv = buscarConv(t, db, convID)

	acao := func(js string) gen.AutomationAction {
		var ac gen.AutomationAction
		if err := json.Unmarshal([]byte(js), &ac); err != nil {
			t.Fatalf("ação de teste ilegível: %v", err)
		}
		return ac
	}

	// 1) iniciar_cadencia: inscreve com a espera do primeiro passo (60 min).
	res, ok := motor.executarAcao(ctx, conta, conv, nil, acao(`{"type":"iniciar_cadencia","cadence_id":"`+cadID.String()+`"}`))
	if !ok {
		t.Fatalf("iniciar_cadencia falhou: %s", res)
	}
	var nextRun time.Time
	if err := db.QueryRow(ctx, `SELECT next_run_at FROM followup_enrollments WHERE account_id=$1 AND cadence_id=$2 AND status='active'`, conta, cadID).Scan(&nextRun); err != nil {
		t.Fatalf("inscrição não criada: %v", err)
	}
	if ate := time.Until(nextRun); ate < 55*time.Minute || ate > 65*time.Minute {
		t.Errorf("primeira espera = %s, queria ~60min", ate)
	}

	// 2) reinscrever é idempotente: segue ok, sem duplicar.
	if _, ok := motor.executarAcao(ctx, conta, conv, nil, acao(`{"type":"iniciar_cadencia","cadence_id":"`+cadID.String()+`"}`)); !ok {
		t.Fatal("reinscrição devia ser ok (idempotente)")
	}
	if got := contar(t, db, `SELECT count(*) FROM followup_enrollments WHERE account_id=$1 AND status='active'`, conta); got != 1 {
		t.Fatalf("inscrições ativas = %d, queria 1", got)
	}

	// 3) parar_cadencia (sem filtro): encerra a inscrição.
	if res, ok := motor.executarAcao(ctx, conta, conv, nil, acao(`{"type":"parar_cadencia"}`)); !ok {
		t.Fatalf("parar_cadencia falhou: %s", res)
	}
	if got := contar(t, db, `SELECT count(*) FROM followup_enrollments WHERE account_id=$1 AND status='active'`, conta); got != 0 {
		t.Fatalf("inscrições ativas após parar = %d, queria 0", got)
	}

	// 4) notificar_equipe: registra na central com o nível pedido.
	if res, ok := motor.executarAcao(ctx, conta, conv, nil, acao(`{"type":"notificar_equipe","message":"lead quente!","channel":"in_app","level":"alerta"}`)); !ok {
		t.Fatalf("notificar_equipe falhou: %s", res)
	}
	var nivel, titulo string
	if err := db.QueryRow(ctx, `SELECT level, title FROM notifications WHERE account_id=$1`, conta).Scan(&nivel, &titulo); err != nil {
		t.Fatalf("notificação não registrada: %v", err)
	}
	if nivel != "alerta" || titulo != "lead quente!" {
		t.Errorf("notificação = %s/%q", nivel, titulo)
	}

	// 5) mensagem_enviada de ponta a ponta: regra + mensagem NOSSA pelo celular
	// (fromMe na ingestão) → a automação notifica.
	mustExec(t, db, `INSERT INTO automation_rules (account_id, name, trigger_type, conditions, actions)
		VALUES ($1,'avisa quando alguém responde','mensagem_enviada','[]','[{"type":"notificar_equipe","message":"humano respondeu","channel":"in_app"}]')`, conta)
	corpo, _ := json.Marshal(map[string]any{
		"message": map[string]any{
			"id": "wamid-" + conta.String()[:8] + "-out", "sender": "5511966665555@s.whatsapp.net",
			"messageType": "text", "text": "resolvido, obrigado!", "fromMe": true,
		},
	})
	var payload gen.WebhookPayload
	_ = json.Unmarshal(corpo, &payload)
	if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, payload); err != nil {
		t.Fatalf("ingestão fromMe: %v", err)
	}
	if got := contar(t, db, `SELECT count(*) FROM notifications WHERE account_id=$1 AND title='humano respondeu'`, conta); got != 1 {
		t.Fatalf("gatilho mensagem_enviada não disparou a automação (notificações=%d)", got)
	}
}

// buscarConv lê a conversa inteira, pela mesma query do código: montar só
// algumas colunas escondia o canal, e a conversa do Instagram passava por
// conversa de WhatsApp.
func buscarConv(t *testing.T, db *pgxpool.Pool, id uuid.UUID) dbv1.Conversation {
	t.Helper()
	var conta uuid.UUID
	if err := db.QueryRow(context.Background(), `SELECT account_id FROM conversations WHERE id=$1`, id).Scan(&conta); err != nil {
		t.Fatalf("buscar conversa: %v", err)
	}
	conv, err := dbv1.New(db).BuscarConversaV1(context.Background(), dbv1.BuscarConversaV1Params{ID: id, AccountID: conta})
	if err != nil {
		t.Fatalf("buscar conversa: %v", err)
	}
	return conv
}
