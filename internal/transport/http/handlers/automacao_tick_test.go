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

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

func TestJanelasDoTick(t *testing.T) {
	agora := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	janela := 5 * time.Minute

	// sem_resposta 24h: pega quem cruzou as 24h no último tick.
	de, ate := janelaSemResposta(agora, duracaoDeHoras(24), janela)
	if !ate.Equal(agora.Add(-24 * time.Hour)) {
		t.Errorf("ate = %v, queria agora-24h", ate)
	}
	if !de.Equal(ate.Add(-janela)) {
		t.Errorf("de = %v, queria ate-janela", de)
	}

	// agendado com offset +60min (1h depois de criada): criada ∈ [agora-65m, agora-60m).
	de, ate = janelaAgendado(agora, duracaoDeMinutos(60), janela)
	if !ate.Equal(agora.Add(-60*time.Minute)) || !de.Equal(agora.Add(-65*time.Minute)) {
		t.Errorf("agendado +60: [%v, %v)", de, ate)
	}
	// Offset negativo (antes da âncora) inverte para o futuro da criação.
	de, ate = janelaAgendado(agora, duracaoDeMinutos(-30), janela)
	if !ate.Equal(agora.Add(30*time.Minute)) || !de.Equal(agora.Add(25*time.Minute)) {
		t.Errorf("agendado -30: [%v, %v)", de, ate)
	}
}

// Dia anda pelo calendário, não por 24 horas fixas. No Brasil dá no mesmo desde
// que o horário de verão acabou; num fuso que ainda o tem, não dá — e o mesmo
// código roda nos dois.
func TestDiaAndaPeloCalendario(t *testing.T) {
	janela := 5 * time.Minute

	// Fuso com horário de verão, no dia da virada: 3 dias depois é o mesmo
	// horário de relógio, e não 72 horas corridas.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("sem tzdata para America/New_York: %v", err)
	}
	antes := time.Date(2026, 3, 6, 9, 0, 0, 0, ny)
	depois := aplicarDuracao(antes, gen.Duracao{Valor: 3, Unidade: gen.Dia})
	if h, m := depois.Hour(), depois.Minute(); h != 9 || m != 0 {
		t.Errorf("3 dias depois de 06/03 09:00 = %v; queria o mesmo horário de relógio", depois)
	}
	if depois.Equal(antes.Add(72 * time.Hour)) {
		t.Error("3 dias virou 72 horas corridas; a soma não passou pelo calendário")
	}

	// Em UTC, sem virada nenhuma, a álgebra antiga continua valendo.
	agora := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	_, ate := janelaAgendado(agora, gen.Duracao{Valor: 2, Unidade: gen.Dia}, janela)
	if querido := agora.Add(-48 * time.Hour); !ate.Equal(querido) {
		t.Errorf("agendado 2 dias: ate = %v, queria %v", ate, querido)
	}
}

// O acervo da v1 não tem unidade nenhuma gravada. Ler uma regra dessas precisa
// dar exatamente o que dava antes desta mudança.
func TestPrazoDoAcervoSemUnidade(t *testing.T) {
	cfg := cfgGatilhoTick{Hours: 48, IntervalMinutes: 30, OffsetMinutes: -120}

	if d := cfg.espera(); d.Valor != 48 || d.Unidade != gen.Hora {
		t.Errorf("espera do acervo = %v, queria 48 horas", d)
	}
	if m := duracaoEmMinutos(cfg.intervalo()); m != 30 {
		t.Errorf("intervalo do acervo = %d min, queria 30", m)
	}
	if m := duracaoEmMinutos(cfg.deslocamento()); m != -120 {
		t.Errorf("deslocamento do acervo = %d min, queria -120", m)
	}

	// E a duração explícita ganha do campo antigo quando as duas existem: é ela
	// que o operador acabou de escrever.
	tresDias := gen.Duracao{Valor: 3, Unidade: gen.Dia}
	cfg.Espera = &tresDias
	if d := cfg.espera(); d != tresDias {
		t.Errorf("espera = %v, queria a duração explícita %v", d, tresDias)
	}
}

func TestEspelhoDoPrazoLegado(t *testing.T) {
	// Meia hora de espera não pode virar zero hora no espelho: zero ali é "sem
	// espera", e a regra dispararia para todo mundo.
	if h := duracaoEmHorasInteiras(gen.Duracao{Valor: 30, Unidade: gen.Minuto}); h != 1 {
		t.Errorf("30 minutos = %d hora(s) no espelho, queria 1", h)
	}
	if h := duracaoEmHorasInteiras(gen.Duracao{Valor: 2, Unidade: gen.Dia}); h != 48 {
		t.Errorf("2 dias = %d horas, queria 48", h)
	}

	// A volta escolhe a maior unidade exata — é o que faz o painel mostrar
	// "3 dias" num passo de cadência gravado como 4320.
	for _, caso := range []struct {
		minutos int
		querido gen.Duracao
	}{
		{0, gen.Duracao{Valor: 0, Unidade: gen.Minuto}},
		{90, gen.Duracao{Valor: 90, Unidade: gen.Minuto}},
		{120, gen.Duracao{Valor: 2, Unidade: gen.Hora}},
		{4320, gen.Duracao{Valor: 3, Unidade: gen.Dia}},
		{10080, gen.Duracao{Valor: 7, Unidade: gen.Dia}},
		{43200, gen.Duracao{Valor: 30, Unidade: gen.Dia}},
	} {
		if d := duracaoLegivelDeMinutos(caso.minutos); d != caso.querido {
			t.Errorf("%d minutos = %v, queria %v", caso.minutos, d, caso.querido)
		}
	}
}

func TestCondicaoEmHorasComUnidade(t *testing.T) {
	valor := "2"
	cond := gen.AutomationCondition{
		Field: gen.ConditionFieldTarefaVenceEmHoras, Operator: gen.Lte, Value: &valor,
	}

	// Sem unidade, 2 é 2 horas: 36 horas até o prazo não casa.
	if comparaHoras(36, cond) {
		t.Error("36h casou com \"lte 2\" sem unidade; deveria ler 2 horas")
	}
	// Com unidade dia, 2 é 48 horas: casa.
	dia := gen.Dia
	cond.Unidade = &dia
	if !comparaHoras(36, cond) {
		t.Error("36h não casou com \"lte 2 dias\"")
	}
}

func TestPeriodicoDispara(t *testing.T) {
	janela := 5 * time.Minute
	// Intervalo de 60min: dispara no tick que cruza o múltiplo de 60.
	em := func(min int) time.Time { return time.Date(2026, 8, 10, 13, min, 0, 0, time.UTC) }
	if !peridicoDispara(em(2), 60, janela) {
		t.Error("13:02 com intervalo 60 devia disparar (cruzou 13:00)")
	}
	if peridicoDispara(em(30), 60, janela) {
		t.Error("13:30 com intervalo 60 não devia disparar")
	}
	// Intervalo menor que o mínimo é elevado a 5 — dispara em todo tick.
	if !peridicoDispara(em(3), 1, janela) {
		t.Error("intervalo 1 (→5) devia disparar em todo tick de 5min")
	}
}

// TestTickAutomacoes_SimulacaoComBanco: uma regra sem_resposta de 1h dispara
// para a conversa em que o lead falou há 1h e a nossa resposta ficou sem
// retorno — e só uma vez (a rede de runs recentes segura o tick sobreposto).
// O silêncio é medido da última fala do LEAD: mensagem NOSSA depois (inclusive
// a da própria automação) não rearma o gatilho — era o loop da "reativação"
// a cada 6h, para sempre.
func TestTickAutomacoes_SimulacaoComBanco(t *testing.T) {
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
	convSilente := uuid.New()    // lead falou há 1h02, respondemos e ele sumiu — dispara
	convRespondida := uuid.New() // lead falou por último (a bola é NOSSA) — não dispara
	convRecente := uuid.New()    // silêncio de só 10min — não dispara
	convReativada := uuid.New()  // a automação acabou de mandar mensagem — NÃO rearma
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM automation_runs WHERE account_id=$1`,
			`DELETE FROM automation_rules WHERE account_id=$1`,
			`DELETE FROM messages WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
	})

	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Tick','')`, conta)
	msg := func(conv uuid.UUID, direcao string, idade time.Duration) {
		mustExec(t, db, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,$3,$4,'x',now()-$5::interval)`,
			conta, conv, direcao, map[string]string{"in": "lead", "out": "ai"}[direcao], idade.String())
	}
	// seed cria a conversa com a última fala do LEAD há idadeIn; ultimaDirecao
	// "out" acrescenta a NOSSA resposta 1min depois — o estado "respondemos e
	// ele sumiu" que o gatilho mede. "in" deixa o lead como última fala: a bola
	// é nossa, sem_resposta não é para essa conversa.
	seed := func(conv uuid.UUID, nome string, idadeIn time.Duration, ultimaDirecao string) {
		mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone, last_message_at) VALUES ($1,$2,$3,'5511900000000',now()-$4::interval)`,
			conv, conta, nome, idadeIn.String())
		msg(conv, "in", idadeIn)
		if ultimaDirecao == "out" {
			msg(conv, "out", idadeIn-time.Minute)
		}
	}
	seed(convSilente, "Silente", 62*time.Minute, "out")
	seed(convRespondida, "Respondida", 62*time.Minute, "in")
	seed(convRecente, "Recente", 10*time.Minute, "out")
	// A regressão do loop: o lead falou há 2h02 (fora da janela [60,65)min) e a
	// automação mandou reativação há 62min. Ancorado em last_message_at, os
	// 62min da NOSSA mensagem caíam na janela e a regra disparava DE NOVO — e de
	// novo a cada hora, para sempre. Ancorado no inbound do lead, silêncio.
	seed(convReativada, "Reativada", 122*time.Minute, "out")
	msg(convReativada, "out", 62*time.Minute)
	mustExec(t, db, `UPDATE conversations SET last_message_at = now()-'62 minutes'::interval WHERE id=$1`, convReativada)

	mustExec(t, db, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'reengaja 1h','sem_resposta','{"trigger_type":"sem_resposta","hours":1}','[]','[{"type":"toggle_agente","enabled":false}]')`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, Log: log})

	// Janela de 5min: 62min de silêncio ∈ [60, 65).
	n, err := motor.RodarTickAutomacoes(ctx, conta, time.Now(), 5*time.Minute)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if n != 1 {
		t.Fatalf("disparos = %d, queria 1 (só a Silente)", n)
	}
	var pausada bool
	if err := db.QueryRow(ctx, `SELECT paused FROM conversations WHERE id=$1`, convSilente).Scan(&pausada); err != nil || !pausada {
		t.Errorf("a ação devia ter pausado a Silente (paused=%v err=%v)", pausada, err)
	}
	if err := db.QueryRow(ctx, `SELECT paused FROM conversations WHERE id=$1`, convRespondida).Scan(&pausada); err != nil || pausada {
		t.Errorf("a Respondida não podia disparar (lead falou por último)")
	}

	// Tick sobreposto logo em seguida: a rede de runs recentes segura.
	n, err = motor.RodarTickAutomacoes(ctx, conta, time.Now(), 5*time.Minute)
	if err != nil || n != 0 {
		t.Fatalf("tick sobreposto: disparos=%d err=%v, queria 0", n, err)
	}
}

// O prazo da tarefa deixou de ser uma lista de cinco opções e virou campo livre
// com unidade. A faixa do contrato passa a precisar de guarda no servidor: não
// há middleware validando o corpo contra o OpenAPI.
func TestPrazoDaTarefaRespeitaAFaixa(t *testing.T) {
	acao := func(min int32) gen.AutomationAction {
		var a gen.AutomationAction
		if err := a.FromActionCriarTarefa(gen.ActionCriarTarefa{Text: "Ligar", DueInMinutes: &min}); err != nil {
			t.Fatalf("montando a ação: %v", err)
		}
		return a
	}

	for _, min := range []int32{5, 1440, 129600} {
		if err := validarAcoes([]gen.AutomationAction{acao(min)}); err != nil {
			t.Errorf("%d minutos foi recusado: %v", min, err)
		}
	}
	for _, min := range []int32{1, 4, 129601} {
		if err := validarAcoes([]gen.AutomationAction{acao(min)}); err == nil {
			t.Errorf("%d minutos passou; está fora da faixa do contrato", min)
		}
	}

	// Ação de outro tipo não é confundida com a de tarefa.
	var outra gen.AutomationAction
	if err := outra.FromActionAdicionarTag(gen.ActionAdicionarTag{}); err != nil {
		t.Fatalf("montando a ação: %v", err)
	}
	if err := validarAcoes([]gen.AutomationAction{outra}); err != nil {
		t.Errorf("ação de tag foi barrada pela guarda do prazo: %v", err)
	}
}

// O eco da própria IA não pode virar mensagem de humano.
//
// Em produção a IA gravou a resposta sem id (o envio devolvia o id e ninguém o
// usava); o eco voltou pelo webhook com id, não casou com nada, entrou como
// `human` e ASSUMIU a conversa. A frase aparecia duas vezes na thread e a IA
// ficava calada até alguém devolver na mão.
func TestEcoDaIANaoViraMensagemHumana(t *testing.T) {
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

	conta, conv := uuid.New(), uuid.New()
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM messages WHERE account_id=$1`,
			`DELETE FROM conversations WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, _ = db.Exec(ctx, sql, conta)
		}
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Eco','')`, conta)
	mustExec(t, db, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Lead','5511900000000')`, conv, conta)

	texto := "Para garantir a segurança das suas informações…"
	q := dbv1.New(db)
	// A IA responde: linha gravada SEM id, como acontece quando o envio falha
	// em carimbar (ou ainda não carimbou).
	if _, err := q.InserirMensagemV1(ctx, dbv1.InserirMensagemV1Params{
		AccountID: conta, ConversationID: conv, Direction: "out", Author: "ai", Type: "text", Body: texto,
	}); err != nil {
		t.Fatalf("gravando a resposta da IA: %v", err)
	}

	// O eco chega pelo webhook com o id do provedor. O id é único POR BANCO
	// (messages.external_id tem unicidade global), então ele sai do uuid da
	// conta: um id fixo colide com o de outra execução na mesma base.
	idEco := "5591920067266:3EB0" + conta.String()
	adotada, err := q.AdotarEcoDaIAV1(ctx, dbv1.AdotarEcoDaIAV1Params{
		ExternalID: &idEco, ConversationID: conv, AccountID: conta, Body: texto,
	})
	if err != nil {
		t.Fatalf("o eco não foi adotado pela linha da IA: %v", err)
	}
	if adotada.Author != "ai" {
		t.Errorf("linha adotada é do autor %q, queria ai", adotada.Author)
	}

	// E o principal: continua UMA mensagem na conversa, não duas.
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1`, conv).Scan(&n); err != nil {
		t.Fatalf("contando: %v", err)
	}
	if n != 1 {
		t.Errorf("a conversa tem %d mensagens; o eco duplicou", n)
	}

	// Um texto diferente NÃO é adotado — senão qualquer mensagem do celular
	// seria confundida com eco e o humano nunca assumiria a conversa.
	outro := "mensagem digitada pelo atendente"
	if _, err := q.AdotarEcoDaIAV1(ctx, dbv1.AdotarEcoDaIAV1Params{
		ExternalID: &idEco, ConversationID: conv, AccountID: conta, Body: outro,
	}); err == nil {
		t.Error("adotou um texto que a IA nunca enviou; humano deixaria de assumir a conversa")
	}
}
