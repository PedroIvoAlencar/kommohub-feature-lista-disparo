package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// corpoDoPromptDoTurno devolve as mensagens que SAÍRAM para o modelo — é a
// asserção que importa: o que o processo mandou, não o que achamos que mandou.
func corpoDoPromptDoTurno(t *testing.T, s *suite) []struct {
	Role    string `json:"role"`
	Content string `json:"content"`
} {
	t.Helper()
	pedido := s.OpenAI.UmaEm(t, "/chat/completions")
	var corpo struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(pedido.Corpo, &corpo); err != nil {
		t.Fatalf("corpo do turno ilegível: %v", err)
	}
	return corpo.Messages
}

// TestVariaveisDoPromptChegamResolvidasAoModelo_Aceitacao: o contrato promete
// cinco variáveis no system prompt há muito tempo, e o modelo recebia as
// chaves literais — o cliente escrevia {{nome_lead}} e a IA lia "{{nome_lead}}".
func TestVariaveisDoPromptChegamResolvidasAoModelo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Claro, Marina!"))
	ctx := context.Background()

	mustExec(t, s.DB, `UPDATE accounts SET name='Sonhar Colchões' WHERE id=$1`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt)
		VALUES ($1,'gpt-4o-mini','Você atende a {{empresa}}. Fale com {{nome_lead}}, que está na etapa {{etapa_atual}}.')`,
		s.ContaID)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage)
		VALUES ($1,$2,'Marina Alves','5583911140001','Vendas','Proposta enviada')`, conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','oi, tudo bem?')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}

	msgs := corpoDoPromptDoTurno(t, s)
	if len(msgs) == 0 || msgs[0].Role != "system" {
		t.Fatalf("a primeira mensagem devia ser o system prompt; veio %+v", msgs)
	}
	sistema := msgs[0].Content
	for _, quero := range []string{"Sonhar Colchões", "Marina", "Proposta enviada"} {
		if !strings.Contains(sistema, quero) {
			t.Errorf("o prompt não recebeu %q:\n%s", quero, sistema)
		}
	}
	if strings.Contains(sistema, "{{") {
		t.Errorf("chave literal chegou ao modelo:\n%s", sistema)
	}
	// "Marina Alves" vira "Marina" — é como uma pessoa escreveria.
	if strings.Contains(sistema, "Marina Alves") {
		t.Errorf("o nome inteiro entrou onde cabia o primeiro:\n%s", sistema)
	}
}

// TestPromptSemVariavelChegaIntactoAoModelo_Aceitacao é o guarda do cache pela
// pilha inteira: o system prompt é o prefixo que TODAS as conversas da conta
// compartilham (prompt_cache_key). Reescrevê-lo, mesmo que cosmeticamente,
// joga fora o cache da conta — foi para proteger isso que a data saiu do
// prompt e foi para o fim.
func TestPromptSemVariavelChegaIntactoAoModelo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("oi"))
	ctx := context.Background()

	const playbook = "Você atende a loja.\n\nSeja breve.   Use no máximo 3 frases."
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini',$2)`,
		s.ContaID, playbook)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911140002')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','oi')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}

	msgs := corpoDoPromptDoTurno(t, s)
	if msgs[0].Content != playbook {
		t.Errorf("o prompt sem variáveis foi reescrito — o cache da conta morre:\nquerido: %q\nveio:    %q",
			playbook, msgs[0].Content)
	}
}

// TestFalaDoAtendenteChegaMarcadaAoModelo_Aceitacao: depois de um handoff e
// volta, a IA precisa saber o que a PESSOA prometeu em nome da empresa — senão
// repete ou contradiz.
func TestFalaDoAtendenteChegaMarcadaAoModelo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Sobre o orçamento..."))
	ctx := context.Background()

	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Atenda bem.')`,
		s.ContaID)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911140003')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'in','lead','text','tem o box baú?', now() - interval '3 minutes'),
		($1,$2,'out','human','text','Te mando o orçamento até amanhã', now() - interval '2 minutes'),
		($1,$2,'in','lead','text','e aí, conseguiu?', now() - interval '1 minute')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}

	var achou bool
	for _, m := range corpoDoPromptDoTurno(t, s) {
		if strings.Contains(m.Content, "[atendente]") && strings.Contains(m.Content, "orçamento até amanhã") {
			achou = true
			if m.Role != "assistant" {
				t.Errorf("a fala do atendente entrou como %q — do lado da empresa ela é assistant", m.Role)
			}
		}
	}
	if !achou {
		t.Error("a promessa do atendente chegou ao modelo sem marca — a IA vai achar que foi ela")
	}
}

// TestContextoDoLeadChegaAoModelo_Aceitacao: o agente para de estar cego. O
// que um vendedor saberia antes de responder — com quem fala, onde o lead
// está, o que ele já informou, o que falta e o que aconteceu antes — chega
// junto da pergunta, e no FIM do prompt, para não quebrar o cache da conta.
func TestContextoDoLeadChegaAoModelo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Claro!"))
	ctx := context.Background()

	mustExec(t, s.DB, `UPDATE accounts SET name='Sonhar Colchões' WHERE id=$1`, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Atenda bem.')`,
		s.ContaID)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, funnel, stage)
		VALUES ($1,$2,'Marina Alves','5583911160001','Vendas','Proposta enviada')`, conv, s.ContaID)

	// Um campo que o lead JÁ respondeu e outro que falta.
	respondido, pendente := uuid.New(), uuid.New()
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, ai_fill_enabled, sort) VALUES
		($1,$2,'lead','Tamanho','text',true,1),
		($3,$2,'lead','Cidade de entrega','text',true,2)`, respondido, s.ContaID, pendente)
	mustExec(t, s.DB, `INSERT INTO custom_field_values (account_id, conversation_id, field_id, value, filled_by)
		VALUES ($1,$2,$3,'casal','ai')`, s.ContaID, conv, respondido)

	// Memória episódica que existia e nunca voltava para o turno.
	mustExec(t, s.DB, `INSERT INTO summaries (account_id, conversation_id, lead_label, intent, objections, next_steps, sentiment)
		VALUES ($1,$2,'Marina','comprar colchão casal','achou caro','enviar proposta','neu')`, s.ContaID, conv)

	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','e aí, tem novidade?')`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}

	msgs := corpoDoPromptDoTurno(t, s)
	final := msgs[len(msgs)-1]
	if final.Role != "system" {
		t.Fatalf("a última mensagem devia ser o contexto (system); veio %q", final.Role)
	}
	for _, quero := range []string{
		"Marina",            // com quem fala
		"Sonhar Colchões",   // por quem atende
		"Proposta enviada",  // onde o lead está
		"casal",             // o que ele JÁ informou
		"Cidade de entrega", // o que falta
		"achou caro",        // o que aconteceu antes
	} {
		if !strings.Contains(final.Content, quero) {
			t.Errorf("o contexto não levou %q:\n%s", quero, final.Content)
		}
	}
	// A instrução que evita a pergunta repetida.
	if !strings.Contains(final.Content, "Não pergunte de novo") {
		t.Errorf("faltou a instrução de não repetir pergunta:\n%s", final.Content)
	}
}

// O tempo entre falas: "vou pensar" de três dias atrás não pode chegar ao
// modelo como a frase imediatamente anterior.
func TestIntervaloEntreFalasChegaAoModelo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Claro!"))
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Atenda bem.')`,
		s.ContaID)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911160002')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, created_at) VALUES
		($1,$2,'in','lead','text','vou pensar e te falo', now() - interval '4 days'),
		($1,$2,'in','lead','text','voltei', now())`, s.ContaID, conv)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	var achou bool
	for _, m := range corpoDoPromptDoTurno(t, s) {
		if strings.Contains(m.Content, "dias depois") && strings.Contains(m.Content, "voltei") {
			achou = true
		}
	}
	if !achou {
		t.Error("a pausa de quatro dias não chegou ao modelo — ele retoma como se fosse a frase seguinte")
	}
}
