package handlers

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestMensagemDaIASaiPeloProvedorECarimbaOID_Aceitacao cobre o caminho FELIZ da
// ação enviar_mensagem_ia, que nunca teve teste — só os guardas de recusa.
//
// Ele percorre o código de produção inteiro: o adapter da OpenAI monta e envia a
// requisição de chat, lê a resposta, e o adapter do uazapi entrega o texto ao
// lead. Nada aqui é dublê de interface; são dois servidores falando o protocolo
// de cada provedor.
//
// A asserção do id não é detalhe. Sem carimbar em messages.external_id o id que
// o provedor devolveu, o eco da nossa própria mensagem volta pelo webhook, não
// casa com nada, entra na thread como fala HUMANA e ASSUME a conversa —
// calando a IA. Aconteceu em produção.
func TestMensagemDaIASaiPeloProvedorECarimbaOID_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA("Oi Marina! Ainda posso te ajudar com o box baú?"))
	ctx := context.Background()

	// A ação exige um agente configurado na conta — é dele que saem o modelo e
	// o prompt do sistema.
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','Você atende a loja.')`,
		s.ContaID)

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911112222')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body) VALUES ($1,$2,'in','lead','quero saber do box baú')`,
		s.ContaID, conv)

	acao := acaoDoContrato(t, map[string]any{
		"type": "enviar_mensagem_ia", "instruction": "Retome a conversa sem cobrar.",
	})

	res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, conv), nil, acao)
	if !ok {
		t.Fatalf("a mensagem da IA devia sair; veio %q", res)
	}

	// 1. A IA foi consultada de verdade, com a instrução da regra.
	pedido := s.OpenAI.UmaEm(t, "/chat/completions")
	if !strings.Contains(string(pedido.Corpo), "Retome a conversa sem cobrar") {
		t.Errorf("a instrução da regra não chegou ao modelo: %s", pedido.Corpo)
	}
	// Match exato: a suíte semeia esta chave e não define a da plataforma —
	// token "não-vazio" passaria até com a chave errada.
	if pedido.Token != "Bearer sk-de-teste" {
		t.Errorf("Authorization = %q, queria a chave da conta", pedido.Token)
	}

	// 2. O texto que o modelo devolveu chegou ao lead, pelo provedor — pela
	// fila do número, que o despachante esvazia no ritmo dele.
	s.WhatsApp.NenhumaEm(t, "/send/text")
	esvaziarFila(t, s, quintaDezHoras)
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if envio["number"] != "5583911112222" {
		t.Errorf("number = %v, queria o telefone do lead", envio["number"])
	}
	if texto, _ := envio["text"].(string); !strings.Contains(texto, "box baú") {
		t.Errorf("o texto enviado não é o que o modelo gerou: %q", texto)
	}

	// 3. O id do provedor foi carimbado — a trava contra o eco virar fala humana.
	var externo *string
	if err := s.DB.QueryRow(ctx,
		`SELECT external_id FROM messages WHERE conversation_id=$1 AND author='ai' ORDER BY created_at DESC LIMIT 1`,
		conv).Scan(&externo); err != nil {
		t.Fatalf("lendo a mensagem gravada: %v", err)
	}
	if externo == nil || *externo == "" {
		t.Fatal("a mensagem da IA ficou sem external_id — o eco dela vai voltar como fala humana e calar a conversa")
	}
	if !strings.HasPrefix(*externo, "wa-") {
		t.Errorf("external_id = %q, queria o id que o PROVEDOR devolveu", *externo)
	}
}

// TestMensagemSimplesDaAutomacaoCarimbaOIDDoProvedor_Aceitacao é a MESMA trava
// do teste acima, na variante sem IA. A ação enviar_mensagem era a única das
// três ações de envio que descartava o id do provedor (corrigida em 4844680) —
// e ficou sem teste: uma regressão ali faria o eco da mensagem automática
// entrar como fala humana e ASSUMIR a conversa, calando a IA.
func TestMensagemSimplesDaAutomacaoCarimbaOIDDoProvedor_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()

	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911113333')`,
		conv, s.ContaID)
	// A Marina já conversou com a loja (semana passada): mensagem proativa
	// para ela é permitida.
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','quero um orçamento', now() - interval '7 days')`,
		s.ContaID, conv)

	acao := acaoDoContrato(t, map[string]any{
		"type": "enviar_mensagem", "text": "Oi {{nome}}, seu orçamento está pronto!",
	})

	res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, conv), nil, acao)
	if !ok {
		t.Fatalf("a mensagem devia sair; veio %q", res)
	}

	// O texto saiu pelo provedor (pela fila do número), com a variável
	// interpolada.
	esvaziarFila(t, s, quintaDezHoras)
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if texto, _ := envio["text"].(string); !strings.Contains(texto, "Oi Marina") {
		t.Errorf("a variável {{nome}} não foi interpolada: %q", texto)
	}

	// E o id que o provedor devolveu está na thread — não um sintético.
	var externo *string
	if err := s.DB.QueryRow(ctx,
		`SELECT external_id FROM messages WHERE conversation_id=$1 AND author='ai' ORDER BY created_at DESC LIMIT 1`,
		conv).Scan(&externo); err != nil {
		t.Fatalf("lendo a mensagem gravada: %v", err)
	}
	if externo == nil || !strings.HasPrefix(*externo, "wa-") {
		got := "<nulo>"
		if externo != nil {
			got = *externo
		}
		t.Fatalf("external_id = %q, queria o id do PROVEDOR — com id sintético o eco volta como fala humana e cala a conversa", got)
	}
}
