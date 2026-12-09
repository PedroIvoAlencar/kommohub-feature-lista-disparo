package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A regra da Sonhar de 20/10/2026: "lead esperando a equipe por 13 minutos →
// ligar a IA". A conversa está com a atendente, o lead escreve e ninguém
// responde; passado o prazo, a IA reassume e já responde a ele.

type cenarioDeEspera struct {
	humano       bool
	pausada      bool
	falaDoLead   string
	esperaLead   time.Duration // há quanto tempo o lead falou
	equipeDepois bool          // a equipe respondeu depois do lead
}

func semeiaLeadEsperandoAEquipe(t *testing.T, s *suite, c cenarioDeEspera) uuid.UUID {
	t.Helper()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt, business_start, business_end, timezone)
		VALUES ($1,'gpt-4o-mini','Atenda bem.','00:00','00:00','America/Sao_Paulo')`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'IA volta após 13 min','lead_aguardando_equipe',
		'{"trigger_type":"lead_aguardando_equipe","espera":{"valor":13,"unidade":"minuto"}}',
		'[]','[{"type":"toggle_agente","enabled":true}]')`, s.ContaID)
	status := "ia"
	if c.humano {
		status = "human"
	}
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, human, paused, status, last_message_at)
		VALUES ($1,$2,'João','5583911170001',$3,$4,$5, now() - $6::interval)`,
		conv, s.ContaID, c.humano, c.pausada, status, c.esperaLead.String())
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
		VALUES ($1,$2,'out','human','text','Esse é o valor do Esquenta Black 🤩', now() - $3::interval - interval '10 minutes')`,
		s.ContaID, conv, c.esperaLead.String())
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
		VALUES ($1,$2,'in','lead','text',$3, now() - $4::interval)`, s.ContaID, conv, c.falaDoLead, c.esperaLead.String())
	if c.equipeDepois {
		mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at)
			VALUES ($1,$2,'out','human','text','Já te mando!', now() - interval '1 minute')`, s.ContaID, conv)
	}
	return conv
}

func TestLeadEsperandoAEquipeDevolveAIA_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi João! Fechando hoje, a entrega sai na próxima semana."))
	ctx := context.Background()
	conv := semeiaLeadEsperandoAEquipe(t, s, cenarioDeEspera{
		humano: true, falaDoLead: "fechando hoje entrega quando?", esperaLead: 15 * time.Minute,
	})

	n, err := s.Srv.RodarTickAutomacoes(ctx, s.ContaID, time.Now(), 5*time.Minute)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	if n != 1 {
		t.Fatalf("disparos = %d, queria 1 — o lead esperou 15 min com prazo de 13", n)
	}
	var humano bool
	var status string
	if err := s.DB.QueryRow(ctx, `SELECT human, status FROM conversations WHERE id=$1`, conv).Scan(&humano, &status); err != nil {
		t.Fatal(err)
	}
	if humano || status == "human" {
		t.Errorf("conversa human=%v status=%q; devia ter voltado para a IA", humano, status)
	}
	if envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t); envio["number"] != "5583911170001" {
		t.Errorf("a resposta foi para %v, queria o lead que esperou", envio["number"])
	}
	var resultado string
	_ = s.DB.QueryRow(ctx, `SELECT result FROM automation_runs WHERE account_id=$1`, s.ContaID).Scan(&resultado)
	if resultado == "" {
		t.Error("a execução precisa ficar no histórico da regra, para a equipe ver por que a IA voltou")
	}

	// O próximo tick (um minuto depois, janelas se sobrepõem) não repete.
	if n, err := s.Srv.RodarTickAutomacoes(ctx, s.ContaID, time.Now().Add(time.Minute), 5*time.Minute); err != nil || n != 0 {
		t.Fatalf("tick seguinte disparou %d (err %v); queria 0", n, err)
	}
	if s.WhatsApp.Total() != 1 {
		t.Errorf("envios = %d; o lead recebeu em duplicata", s.WhatsApp.Total())
	}
}

func TestLeadEsperandoAEquipeRespeitaOsFreios_SimulacaoComBanco(t *testing.T) {
	casos := map[string]cenarioDeEspera{
		"fila antiga: o prazo venceu antes deste tick": {humano: true, falaDoLead: "quanto fica?", esperaLead: 40 * time.Minute},
		"lead só agradeceu":                            {humano: true, falaDoLead: "Tá bem, obrigada", esperaLead: 15 * time.Minute},
		"lead só mandou emoji":                         {humano: true, falaDoLead: "👍🏽", esperaLead: 15 * time.Minute},
		"conversa pausada de propósito":                {humano: true, pausada: true, falaDoLead: "quanto fica?", esperaLead: 15 * time.Minute},
		"a equipe já respondeu":                        {humano: true, falaDoLead: "quanto fica?", esperaLead: 15 * time.Minute, equipeDepois: true},
		"conversa já é da IA":                          {humano: false, falaDoLead: "quanto fica?", esperaLead: 15 * time.Minute},
	}
	for nome, c := range casos {
		t.Run(nome, func(t *testing.T) {
			s := novaSuite(t, comWhatsApp(), comIA("oi"))
			semeiaLeadEsperandoAEquipe(t, s, c)
			n, err := s.Srv.RodarTickAutomacoes(context.Background(), s.ContaID, time.Now(), 5*time.Minute)
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
			if n != 0 {
				t.Errorf("disparos = %d; queria 0", n)
			}
			s.WhatsApp.NenhumaEm(t, "/send/text")
		})
	}
}
