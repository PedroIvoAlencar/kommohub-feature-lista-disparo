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
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
)

func TestTelefoneDoJID(t *testing.T) {
	casos := []struct{ jid, quer string }{
		{"5511999998888@s.whatsapp.net", "5511999998888"},
		{"5511999998888:12@s.whatsapp.net", "5511999998888"}, // sufixo de aparelho
		{"5511999998888", "5511999998888"},
		{"+55 (11) 99999-8888", "5511999998888"},
		{"status@broadcast", ""}, // difusão: sem dígitos, sem ingestão
		{"", ""},
	}
	for _, c := range casos {
		if got := telefoneDoJID(c.jid); got != c.quer {
			t.Errorf("telefoneDoJID(%q) = %q, queria %q", c.jid, got, c.quer)
		}
	}
}

func TestContemPalavra(t *testing.T) {
	palavras := []string{"parar", "sair", "cancelar"}
	casos := []struct {
		texto string
		quer  bool
	}{
		{"PARAR", true},
		{"quero parar!", true},
		{"vou preparar o pedido", false}, // substring não é opt-out
		{"Sair.", true},
		{"tudo bem?", false},
		{"", false},
	}
	for _, c := range casos {
		if got := contemPalavra(palavras, c.texto); got != c.quer {
			t.Errorf("contemPalavra(%q) = %v, queria %v", c.texto, got, c.quer)
		}
	}
}

func TestDentroDoHorario(t *testing.T) {
	sp := "America/Sao_Paulo"
	em := func(hora int) time.Time {
		loc, _ := time.LoadLocation(sp)
		return time.Date(2026, 8, 10, hora, 30, 0, 0, loc)
	}
	casos := []struct {
		nota        string
		inicio, fim string
		agora       time.Time
		quer        bool
	}{
		{"meio do expediente", "08:00", "19:00", em(14), true},
		{"antes de abrir", "08:00", "19:00", em(6), false},
		{"depois de fechar", "08:00", "19:00", em(22), false},
		{"janela cruzando a meia-noite, dentro", "22:00", "06:00", em(23), true},
		{"janela cruzando a meia-noite, fora", "22:00", "06:00", em(12), false},
		// Regressão: expediente que fecha exatamente à meia-noite (fim="00:00")
		// é o caso que a versão antiga de avaliadorDeExpediente (followup_tick.go)
		// travava para sempre — via ficava minuto 0, não 1440, e "minuto ≥ 420 e
		// minuto < 0" nunca era verdade.
		{"fecha à meia-noite, dentro do expediente", "07:00", "00:00", em(23), true},
		{"fecha à meia-noite, fora do expediente", "07:00", "00:00", em(3), false},
		{"config vazia não cala a IA", "", "", em(3), true},
		{"inicio igual ao fim = sempre", "08:00", "08:00", em(3), true},
	}
	for _, c := range casos {
		if got := dentroDoHorario(c.inicio, c.fim, sp, c.agora); got != c.quer {
			t.Errorf("%s: dentroDoHorario(%q,%q) = %v, queria %v", c.nota, c.inicio, c.fim, got, c.quer)
		}
	}
}

func TestAgenteAtendeNestaEtapa(t *testing.T) {
	inicial := uuid.New()
	proposta := uuid.New()
	fechado := uuid.New()
	outraConta := uuid.New() // etapa que existe, mas não está na lista liberada

	casos := []struct {
		nota       string
		permitidas []uuid.UUID
		etapaAtual uuid.UUID
		quer       bool
	}{
		{
			"sem restrição configurada: atende em qualquer etapa — é o estado de toda conta hoje",
			nil, proposta, true,
		},
		{
			"lista vazia (não nil) enviada explicitamente: mesmo efeito de nil",
			[]uuid.UUID{}, proposta, true,
		},
		{
			"etapa não resolvida (conta solo, sem Kommo): não há o que filtrar",
			[]uuid.UUID{inicial, proposta}, uuid.Nil, true,
		},
		{
			"etapa atual está na lista liberada",
			[]uuid.UUID{inicial, proposta}, proposta, true,
		},
		{
			"etapa atual não está na lista liberada",
			[]uuid.UUID{inicial, proposta}, fechado, false,
		},
		{
			"restrição configurada, mas a etapa é de outro conjunto qualquer",
			[]uuid.UUID{inicial}, outraConta, false,
		},
	}
	for _, c := range casos {
		if got := agenteAtendeNestaEtapa(c.permitidas, c.etapaAtual); got != c.quer {
			t.Errorf("%s: agenteAtendeNestaEtapa(...) = %v, queria %v", c.nota, got, c.quer)
		}
	}
}

// TestIngestaoWhatsApp_SimulacaoComBanco é a espinha de ponta a ponta: payload
// REAL do uazapi (o parser do adapter é o de produção) contra um banco com o
// schema v1. Conta solo: a conversa nasce sem vínculo de card, a mensagem entra
// uma vez só (reentrega deduplicada), e mensagem nossa não soma não-lido.
// Roda só com VARREDURA_TEST_DB (o mesmo Postgres da simulação da varredura).
func TestIngestaoWhatsApp_SimulacaoComBanco(t *testing.T) {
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
		_, _ = db.Exec(ctx, `DELETE FROM messages WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM webhook_events WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	// Conta SOLO: subdomínio vazio — sem Kommo, sem credencial.
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Solo','')`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, WhatsApp: uazapi.New(log), Log: log})

	// external_id tem UNIQUE GLOBAL no schema v1 — ids por run mantêm o teste
	// imune a sobras de execuções interrompidas.
	wamid := func(n string) string { return "wamid-" + conta.String()[:8] + "-" + n }

	payload := func(id, texto string, deNos bool) gen.WebhookPayload {
		corpo, _ := json.Marshal(map[string]any{
			"EventType": "messages",
			"message": map[string]any{
				"id":               id,
				"sender":           "5511988887777@s.whatsapp.net",
				"senderName":       "Maria",
				"messageType":      "text",
				"text":             texto,
				"fromMe":           deNos,
				"messageTimestamp": time.Now().UnixMilli(),
			},
		})
		var p gen.WebhookPayload
		_ = json.Unmarshal(corpo, &p)
		return p
	}

	// 1) Primeira mensagem do lead: cria a conversa (sem card — conta solo).
	n, err := motor.ProcessarEventoWhatsApp(ctx, conta, payload(wamid("1"), "olá, quero um orçamento", false))
	if err != nil {
		t.Fatalf("ingestão 1: %v", err)
	}
	if n != 1 {
		t.Fatalf("ingeridos = %d, queria 1", n)
	}
	var convID uuid.UUID
	var fone, chat, nome string
	var lead *int64
	var naoLidas int
	linha := db.QueryRow(ctx, `SELECT id, phone, chat_id, name, external_lead_id, unread FROM conversations WHERE account_id=$1`, conta)
	if err := linha.Scan(&convID, &fone, &chat, &nome, &lead, &naoLidas); err != nil {
		t.Fatalf("conversa não criada: %v", err)
	}
	if fone != "5511988887777" || chat != "5511988887777@s.whatsapp.net" || nome != "Maria" {
		t.Errorf("conversa = tel %q chat %q nome %q", fone, chat, nome)
	}
	if lead != nil {
		t.Errorf("conta solo não podia ganhar card, veio %d", *lead)
	}
	if naoLidas != 1 {
		t.Errorf("unread = %d, queria 1", naoLidas)
	}

	// 2) Reentrega do MESMO id: não duplica a mensagem.
	if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, payload(wamid("1"), "olá, quero um orçamento", false)); err != nil {
		t.Fatalf("reentrega: %v", err)
	}
	if got := contar(t, db, `SELECT count(*) FROM messages WHERE account_id=$1`, conta); got != 1 {
		t.Fatalf("reentrega duplicou: %d mensagens, queria 1", got)
	}

	// 3) Segunda mensagem: MESMA conversa, não-lido acumula.
	if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, payload(wamid("2"), "vocês atendem no sábado?", false)); err != nil {
		t.Fatalf("ingestão 2: %v", err)
	}
	if got := contar(t, db, `SELECT count(*) FROM conversations WHERE account_id=$1`, conta); got != 1 {
		t.Fatalf("segunda mensagem criou outra conversa: %d", got)
	}
	if got := contar(t, db, `SELECT unread FROM conversations WHERE id=$1`, convID); got != 2 {
		t.Errorf("unread = %d, queria 2", got)
	}

	// 4) Mensagem NOSSA (enviada pelo celular): direção out, autor humano, e o
	// não-lido não mexe — quem tem que ler somos nós, não o lead.
	if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, payload(wamid("3"), "atendemos sim!", true)); err != nil {
		t.Fatalf("ingestão fromMe: %v", err)
	}
	var dir, autor string
	if err := db.QueryRow(ctx, `SELECT direction, author FROM messages WHERE account_id=$1 AND external_id=$2`, conta, wamid("3")).Scan(&dir, &autor); err != nil {
		t.Fatalf("mensagem nossa não gravada: %v", err)
	}
	if dir != "out" || autor != "human" {
		t.Errorf("mensagem nossa = %s/%s, queria out/human", dir, autor)
	}
	if got := contar(t, db, `SELECT unread FROM conversations WHERE id=$1`, convID); got != 2 {
		t.Errorf("mensagem nossa mexeu no unread: %d, queria 2", got)
	}
}

func contar(t *testing.T, db *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("contar (%s): %v", sql, err)
	}
	return n
}

// TestIngestaoWhatsApp_AudioSemCredencialNaoDerrubaAIngestao é a rede de
// segurança do conserto de áudio: a conta não tem chave da OpenAI (o caso mais
// comum — nem toda conta paga tem), e mesmo assim a mensagem de áudio precisa
// ser GRAVADA. O bug que isto pega: s.credenciais entra nil quando o servidor
// sobe sem o serviço de credenciais (como este harness de teste), e
// s.credenciais.OpenAI(...) sem guarda de nil derruba a ingestão INTEIRA com
// pânico — não só a transcrição, a mensagem em si nunca seria gravada.
func TestIngestaoWhatsApp_AudioSemCredencialNaoDerrubaAIngestao(t *testing.T) {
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
		_, _ = db.Exec(ctx, `DELETE FROM messages WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM webhook_events WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Audio','')`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Deps SEM Credenciais — o mesmo shape do harness acima. É o que faz
	// s.credenciais valer nil e expõe a falta de guarda.
	motor := NovoServidor(Deps{Pool: db, WhatsApp: uazapi.New(log), Log: log})

	wamid := "wamid-audio-" + conta.String()[:8]
	corpo, _ := json.Marshal(map[string]any{
		"EventType": "messages",
		"message": map[string]any{
			"id":               wamid,
			"sender":           "5511988887777@s.whatsapp.net",
			"senderName":       "Maria",
			"messageType":      "audioMessage",
			"fromMe":           false,
			"messageTimestamp": time.Now().UnixMilli(),
		},
	})
	var payload gen.WebhookPayload
	_ = json.Unmarshal(corpo, &payload)

	n, err := motor.ProcessarEventoWhatsApp(ctx, conta, payload)
	if err != nil {
		t.Fatalf("ingestão de áudio sem credencial não deveria falhar: %v", err)
	}
	if n != 1 {
		t.Fatalf("ingeridos = %d, queria 1", n)
	}

	var tipo, transcricao string
	if err := db.QueryRow(ctx, `SELECT type, transcription FROM messages WHERE account_id=$1 AND external_id=$2`,
		conta, wamid).Scan(&tipo, &transcricao); err != nil {
		t.Fatalf("mensagem de áudio não foi gravada: %v", err)
	}
	if tipo != "audio" {
		t.Errorf("type = %q, queria %q", tipo, "audio")
	}
	if transcricao != "" {
		t.Errorf("sem chave da OpenAI, transcription deveria ficar vazia; veio %q", transcricao)
	}
}

// TestIngestaoAchaConversaComESemNonoDigito_SimulacaoComBanco: o WhatsApp
// entrega muitos celulares antigos SEM o nono dígito (553188887777), e a
// conversa pode ter nascido COM ele — de uma planilha importada ou de outra
// grafia do provedor. A primeira mensagem tem de cair na conversa que já
// existe, e não abrir uma segunda. Nos dois sentidos.
func TestIngestaoAchaConversaComESemNonoDigito_SimulacaoComBanco(t *testing.T) {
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

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, WhatsApp: uazapi.New(log), Log: log})

	casos := []struct {
		nome        string
		gravado     string // como a conversa está no banco
		jidRecebido string // como o WhatsApp entrega
	}{
		{"gravada com o 9, chega sem", "5531988887777", "553188887777@s.whatsapp.net"},
		{"gravada sem o 9, chega com", "553188887777", "5531988887777@s.whatsapp.net"},
	}
	for i, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			conta := uuid.New()
			t.Cleanup(func() {
				_, _ = db.Exec(ctx, `DELETE FROM messages WHERE account_id=$1`, conta)
				_, _ = db.Exec(ctx, `DELETE FROM conversations WHERE account_id=$1`, conta)
				_, _ = db.Exec(ctx, `DELETE FROM webhook_events WHERE account_id=$1`, conta)
				_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
			})
			executar := func(sql string, args ...any) {
				t.Helper()
				if _, err := db.Exec(ctx, sql, args...); err != nil {
					t.Fatalf("preparar: %v", err)
				}
			}
			contarNoBanco := func(sql string, args ...any) int {
				t.Helper()
				var n int
				if err := db.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
					t.Fatalf("contar: %v", err)
				}
				return n
			}
			executar(`INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Nono Digito','')`, conta)
			existente := uuid.New()
			executar(`INSERT INTO conversations (id, account_id, name, phone, chat_id) VALUES ($1,$2,'Lead da planilha',$3,'')`,
				existente, conta, c.gravado)

			corpo, _ := json.Marshal(map[string]any{
				"EventType": "messages",
				"message": map[string]any{
					"id":               "wamid-nono-" + conta.String()[:8] + "-" + string(rune('a'+i)),
					"sender":           c.jidRecebido,
					"senderName":       "Paula",
					"messageType":      "text",
					"text":             "oi, vi o anúncio",
					"fromMe":           false,
					"messageTimestamp": time.Now().UnixMilli(),
				},
			})
			var p gen.WebhookPayload
			_ = json.Unmarshal(corpo, &p)
			if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, p); err != nil {
				t.Fatalf("ingestão: %v", err)
			}

			if got := contarNoBanco(`SELECT count(*) FROM conversations WHERE account_id=$1`, conta); got != 1 {
				t.Fatalf("a mensagem abriu outra conversa: %d conversas, queria 1", got)
			}
			var chat string
			if err := db.QueryRow(ctx, `SELECT chat_id FROM conversations WHERE id=$1`, existente).Scan(&chat); err != nil {
				t.Fatalf("ler conversa: %v", err)
			}
			if chat != c.jidRecebido {
				t.Errorf("a conversa existente devia ganhar o chat_id %q, ficou %q", c.jidRecebido, chat)
			}
			if got := contarNoBanco(`SELECT count(*) FROM messages WHERE conversation_id=$1`, existente); got != 1 {
				t.Errorf("a mensagem devia estar na conversa existente: %d", got)
			}
		})
	}
}
