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

// TestFalaAutomaticaDoCanal_SimulacaoComBanco reproduz o Salesbot do Kommo de
// 15/10/2026 pelo caminho de produção (payload real do uazapi): o mesmo texto
// sai como fromMe em conversa atrás de conversa, cada vez com um link curto
// diferente. As duas primeiras ainda assumem — não há como saber que é robô —,
// a terceira não. Fala curta repetida e fala única seguem sendo de gente.
func TestFalaAutomaticaDoCanal_SimulacaoComBanco(t *testing.T) {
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
		_, _ = db.Exec(ctx, `DELETE FROM ai_agents WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Salesbot','')`, conta)
	// A exceção do robô é opção da conta: esta tem o Salesbot no número.
	mustExec(t, db, `INSERT INTO ai_agents (account_id, ignorar_fala_automatica) VALUES ($1, true)`, conta)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, WhatsApp: uazapi.New(log), Log: log})

	seq := 0
	enviar := func(fone, texto string, deNos bool) {
		t.Helper()
		seq++
		corpo, _ := json.Marshal(map[string]any{
			"EventType": "messages",
			"message": map[string]any{
				"id":               "wamid-" + conta.String()[:8] + "-" + string(rune('a'+seq/26)) + string(rune('a'+seq%26)),
				"sender":           fone + "@s.whatsapp.net",
				"senderName":       "Lead " + fone[len(fone)-2:],
				"messageType":      "text",
				"text":             texto,
				"fromMe":           deNos,
				"messageTimestamp": time.Now().UnixMilli(),
			},
		})
		var p gen.WebhookPayload
		_ = json.Unmarshal(corpo, &p)
		if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, p); err != nil {
			t.Fatalf("ingestão de %q: %v", texto, err)
		}
	}
	conversa := func(fone string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(ctx, `SELECT id FROM conversations WHERE account_id=$1 AND phone=$2`, conta, fone).Scan(&id); err != nil {
			t.Fatalf("conversa de %s: %v", fone, err)
		}
		return id
	}
	assumida := func(fone string) bool {
		t.Helper()
		var h bool
		if err := db.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conversa(fone)).Scan(&h); err != nil {
			t.Fatalf("human de %s: %v", fone, err)
		}
		return h
	}
	// O link curto do Kommo muda por lead; a caixa e os espaços também variam
	// entre um disparo e outro.
	cindy := func(link string) string {
		return "Olá meu nome é Cindy e darei prosseguimento ao seu atendimento 😊\n\nClique no link: https://kommo.cc/K/" + link
	}

	leads := []string{"5531900000001", "5531900000002", "5531900000003"}
	for _, f := range leads {
		enviar(f, "oi, vi o anúncio da chácara", false)
	}
	enviar(leads[0], cindy("AAA111"), true)
	enviar(leads[1], cindy("BBB222"), true)
	if !assumida(leads[0]) || !assumida(leads[1]) {
		t.Fatal("as duas primeiras vezes do robô ainda não têm como ser reconhecidas: deviam assumir")
	}
	enviar(leads[2], "OLÁ   meu nome é Cindy e darei prosseguimento ao seu atendimento 😊 Clique no link: https://kommo.cc/K/CCC333", true)
	if assumida(leads[2]) {
		t.Fatal("a terceira vez do mesmo texto é robô do canal: a conversa não podia ser assumida")
	}

	// O turno olha ATRÁS da fala automática e acha a do lead.
	ult, ok := motor.falaDoLeadAResponder(ctx, conta, conversa(leads[2]))
	if !ok || ult.Direction != "in" || ult.Body != "oi, vi o anúncio da chácara" {
		t.Fatalf("falaDoLeadAResponder = %q/%v, queria a fala do lead", ult.Body, ok)
	}

	// Depois que a IA responde, não há mais o que responder.
	mustExec(t, db, `INSERT INTO messages (account_id, conversation_id, direction, author, body)
		VALUES ($1,$2,'out','ai','Oi! A chácara está por R$ 79.900.')`, conta, conversa(leads[2]))
	if _, ok := motor.falaDoLeadAResponder(ctx, conta, conversa(leads[2])); ok {
		t.Fatal("com a IA já tendo respondido, o turno não podia achar fala do lead pendente")
	}

	// Fala curta se repete entre atendentes de verdade: continua assumindo.
	outros := []string{"5531900000004", "5531900000005", "5531900000006"}
	for _, f := range outros {
		enviar(f, "quero saber o preço", false)
		enviar(f, "bom dia, tudo bem?", true)
	}
	if !assumida(outros[2]) {
		t.Fatal("fala curta repetida é de gente: a terceira conversa devia ser assumida")
	}

	// Uma fala que não se repete é uma pessoa atendendo, mesmo depois do robô.
	enviar(leads[2], "Oi, aqui é a Ana da equipe, vou te mandar as fotos da chácara agora mesmo.", true)
	if !assumida(leads[2]) {
		t.Fatal("fala única de uma pessoa devia assumir a conversa")
	}
}

// TestFalaRepetidaDaEquipePausaPorPadrao é o caso da Sonhar de 16/10/2026: a
// atendente manda do celular a mesma mensagem pronta ("Dados para entrega…")
// em conversa atrás de conversa. Sem a opção ignorar_fala_automatica — o
// padrão de toda conta —, cada uma dessas falas é de gente e pausa a IA,
// inclusive a terceira, que antes passava por robô e deixava a IA falando
// junto com a equipe. E o turno não olha atrás dela: a equipe já respondeu.
func TestFalaRepetidaDaEquipePausaPorPadrao(t *testing.T) {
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
		_, _ = db.Exec(ctx, `DELETE FROM ai_agents WHERE account_id=$1`, conta)
		_, _ = db.Exec(ctx, `DELETE FROM accounts WHERE id=$1`, conta)
	})
	mustExec(t, db, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Sim Loja','')`, conta)
	mustExec(t, db, `INSERT INTO ai_agents (account_id) VALUES ($1)`, conta) // opção no padrão

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	motor := NovoServidor(Deps{Pool: db, WhatsApp: uazapi.New(log), Log: log})

	seq := 0
	enviar := func(fone, texto string, deNos bool) {
		t.Helper()
		seq++
		corpo, _ := json.Marshal(map[string]any{
			"EventType": "messages",
			"message": map[string]any{
				"id":               "wamid-" + conta.String()[:8] + "-" + string(rune('a'+seq/26)) + string(rune('a'+seq%26)),
				"sender":           fone + "@s.whatsapp.net",
				"senderName":       "Lead " + fone[len(fone)-2:],
				"messageType":      "text",
				"text":             texto,
				"fromMe":           deNos,
				"messageTimestamp": time.Now().UnixMilli(),
			},
		})
		var p gen.WebhookPayload
		_ = json.Unmarshal(corpo, &p)
		if _, err := motor.ProcessarEventoWhatsApp(ctx, conta, p); err != nil {
			t.Fatalf("ingestão de %q: %v", texto, err)
		}
	}
	conversa := func(fone string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(ctx, `SELECT id FROM conversations WHERE account_id=$1 AND phone=$2`, conta, fone).Scan(&id); err != nil {
			t.Fatalf("conversa de %s: %v", fone, err)
		}
		return id
	}
	assumida := func(fone string) bool {
		t.Helper()
		var h bool
		if err := db.QueryRow(ctx, `SELECT human FROM conversations WHERE id=$1`, conversa(fone)).Scan(&h); err != nil {
			t.Fatalf("human de %s: %v", fone, err)
		}
		return h
	}

	pronta := "Dados para entrega 🚛😍\nNome completo\nCPF\nTelefone para contato\nCEP\nEndereço\nPonto de referência"
	leads := []string{"5583900000001", "5583900000002", "5583900000003"}
	for _, f := range leads {
		enviar(f, "quero fechar o colchão queen", false)
		enviar(f, pronta, true)
		if !assumida(f) {
			t.Fatalf("mensagem pronta da atendente em %s devia pausar a IA: sem a opção, fala da equipe é de gente", f)
		}
	}
	if _, ok := motor.falaDoLeadAResponder(ctx, conta, conversa(leads[2])); ok {
		t.Fatal("a atendente já respondeu: o turno não podia achar fala do lead pendente")
	}
}
