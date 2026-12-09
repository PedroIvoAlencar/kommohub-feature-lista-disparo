package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Fora do expediente, o turno era DESCARTADO — quem escrevia 19h05 nunca
// recebia resposta, nem no dia seguinte. Três lugares prometiam o contrário
// (agent.ErrForaDoHorario, a migração 00006 e o contrato), e o erro nunca era
// usado. Esta é a passada que cumpre a promessa: na abertura, o tick responde
// quem ficou esperando.

// semeiaEsperaDaNoite monta a conta com o expediente ABERTO agora e a
// conversa de um lead que escreveu duas horas atrás — antes da abertura — e
// não foi respondido.
//
// O expediente é uma janela em volta do relógio de quem roda o teste, e não
// 08:00–19:00 fixo: com horário fixo, o teste principal falhava à noite (a
// passada só roda com a conta aberta) e os de guarda passavam à noite pelo
// motivo errado — "0 turnos" porque a conta estava fechada, não porque o
// guarda barrou. A passada tem de ser provada aberta, a qualquer hora do CI.
func semeiaEsperaDaNoite(t *testing.T, s *suite, foraDoHorario bool) uuid.UUID {
	t.Helper()
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	agora := time.Now().In(sp)
	abre, fecha := agora.Add(-time.Hour).Format("15:04"), agora.Add(time.Hour).Format("15:04")
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt, business_start, business_end, timezone, responder_fora_do_horario)
		VALUES ($1,'gpt-4o-mini','Atenda bem.',$3,$4,'America/Sao_Paulo',$2)`, s.ContaID, foraDoHorario, abre, fecha)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, last_message_at)
		VALUES ($1,$2,'Marina','5583911150001', now() - interval '2 hours')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
		VALUES ($1,$2,'in','lead','text','vocês têm box baú?', now() - interval '2 hours')`, s.ContaID, conv)
	return conv
}

func TestTurnoAdiadoRespondeNaAbertura_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Temos sim! Qual tamanho você procura?"))
	ctx := context.Background()
	semeiaEsperaDaNoite(t, s, true)

	n, err := s.Srv.RodarTurnosAdiadosDaConta(ctx, s.ContaID, 24*time.Hour)
	if err != nil {
		t.Fatalf("passada: %v", err)
	}
	if n != 1 {
		t.Fatalf("turnos rodados = %d, queria 1 — o lead da noite ficou sem resposta", n)
	}
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if envio["number"] != "5583911150001" {
		t.Errorf("a resposta foi para %v, queria o lead que esperou", envio["number"])
	}

	// A passada seguinte não responde de novo — agora a última mensagem é
	// NOSSA, e o guarda de "a última fala ainda é do lead" barra antes de
	// qualquer chamada ao modelo. (O cadeado entre tasks é outro guarda,
	// provado no teste abaixo.)
	n, err = s.Srv.RodarTurnosAdiadosDaConta(ctx, s.ContaID, 24*time.Hour)
	if err != nil {
		t.Fatalf("segunda passada: %v", err)
	}
	if n != 0 || s.WhatsApp.Total() != 1 {
		t.Errorf("a segunda passada respondeu de novo (n=%d, envios=%d) — o lead recebe em duplicata a cada 5 minutos",
			n, s.WhatsApp.Total())
	}
}

// A flag é o interruptor: conta que não pediu não muda de comportamento.
func TestSemAFlagOTurnoAdiadoNaoRoda_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("oi"))
	semeiaEsperaDaNoite(t, s, false)

	n, err := s.Srv.RodarTurnosAdiadosDaConta(context.Background(), s.ContaID, 24*time.Hour)
	if err != nil {
		t.Fatalf("passada: %v", err)
	}
	if n != 0 {
		t.Errorf("turnos = %d com a flag desligada — o deploy mudaria o comportamento de todas as contas", n)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")
}

// Conversa já respondida, pausada ou assumida por humano fica de fora — e
// mensagem velha demais também: responder às 8h o que foi dito anteontem é
// pior do que não responder.
func TestTurnoAdiadoRespeitaOsGuardas_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("oi"))
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt, responder_fora_do_horario)
		VALUES ($1,'gpt-4o-mini','Atenda bem.',true)`, s.ContaID)

	semear := func(nome, telefone string, paused, human bool, idade string, respondida bool) {
		id := uuid.New()
		mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, paused, human, last_message_at)
			VALUES ($1,$2,$3,$4,$5,$6, now() - $7::interval)`, id, s.ContaID, nome, telefone, paused, human, idade)
		mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
			VALUES ($1,$2,'in','lead','text','oi', now() - $3::interval)`, s.ContaID, id, idade)
		if respondida {
			mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
				VALUES ($1,$2,'out','ai','text','já respondi', now())`, s.ContaID, id)
		}
	}
	semear("Pausada", "5583911150010", true, false, "1 hour", false)
	semear("Assumida", "5583911150011", false, true, "1 hour", false)
	semear("Ja respondida", "5583911150012", false, false, "1 hour", true)
	semear("Antiga demais", "5583911150013", false, false, "3 days", false)

	n, err := s.Srv.RodarTurnosAdiadosDaConta(ctx, s.ContaID, 24*time.Hour)
	if err != nil {
		t.Fatalf("passada: %v", err)
	}
	if n != 0 {
		t.Errorf("turnos = %d, queria 0 — nenhuma dessas conversas devia ser respondida\n%s", n, s.WhatsApp.resumo())
	}
}

// TestTurnoAdiadoRespeitaOCadeadoDeOutroProcesso_SimulacaoComBanco isola o
// guarda que o teste acima NÃO exercita: durante um deploy rolante há duas
// tasks no ar, as duas veem a mesma conversa esperando resposta, e as duas
// chegariam ao modelo. O cadeado tem chave (conversa, mensagem de entrada) —
// quem perde a corrida sai sem gastar chamada nem falar com o lead.
func TestTurnoAdiadoRespeitaOCadeadoDeOutroProcesso_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("oi"))
	ctx := context.Background()
	conv := semeiaEsperaDaNoite(t, s, true)

	// O "outro processo" reivindica primeiro.
	var idDaEntrada uuid.UUID
	if err := s.DB.QueryRow(ctx,
		`SELECT id FROM messages WHERE conversation_id=$1 AND direction='in' ORDER BY created_at DESC LIMIT 1`,
		conv).Scan(&idDaEntrada); err != nil {
		t.Fatalf("lendo a mensagem do lead: %v", err)
	}
	mustExec(t, s.DB, `INSERT INTO agent_turn_claims (conversation_id, inbound_message_id) VALUES ($1,$2)`,
		conv, idDaEntrada)

	n, err := s.Srv.RodarTurnosAdiadosDaConta(ctx, s.ContaID, 24*time.Hour)
	if err != nil {
		t.Fatalf("passada: %v", err)
	}
	if n != 0 {
		t.Errorf("turnos = %d — as duas tasks responderiam, e o lead receberia em duplicata", n)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")
}
