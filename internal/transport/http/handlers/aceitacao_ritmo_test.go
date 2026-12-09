package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// O ritmo pela pilha inteira: o lead vê "digitando", recebe a resposta em
// duas mensagens, e — o que mais importa — a thread guarda DUAS linhas, cada
// uma com o id que o provedor devolveu.
//
// Essa última asserção é a que protege o produto: AdotarEcoDaIAV1 casa o eco
// do webhook pelo body EXATO. Gravar uma linha e enviar duas faria o eco da
// segunda não casar com nada, entrar como fala HUMANA e ASSUMIR a conversa,
// calando a IA — o incidente que o carimbo de external_id existe para evitar.

const respostaLonga = "Temos o box baú king por 2.400 reais, com entrega em toda a região. " +
	"Ele vem com o baú inteiriço, que é o que mais sai aqui na loja. " +
	"Se quiser, eu separo um horário para você ver de perto quando quiser."

func semeiaConversaComRitmo(t *testing.T, s *suite, ritmo string) uuid.UUID {
	t.Helper()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt, ritmo_resposta)
		VALUES ($1,'gpt-4o-mini','Atenda bem.',$2)`, s.ContaID, ritmo)
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911170001')`,
		conv, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body)
		VALUES ($1,$2,'in','lead','text','tem box baú?')`, s.ContaID, conv)
	return conv
}

func TestRespostaSaiEmDuasMensagensComDigitando_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA(respostaLonga))
	ctx := context.Background()
	conv := semeiaConversaComRitmo(t, s, "natural")

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}

	// 1. O lead viu "digitando" antes de receber.
	if n := len(s.WhatsApp.Em("/message/presence")); n == 0 {
		t.Errorf("nenhum aviso de digitando saiu:\n%s", s.WhatsApp.resumo())
	}

	// 2. A resposta chegou em duas mensagens, e nada se perdeu.
	envios := s.WhatsApp.Em("/send/text")
	if len(envios) != 2 {
		t.Fatalf("envios = %d, queria 2\n%s", len(envios), s.WhatsApp.resumo())
	}
	enviados := make([]string, 0, len(envios))
	var junto string
	for _, e := range envios {
		texto, _ := e.JSON(t)["text"].(string)
		enviados = append(enviados, texto)
		junto += texto + " "
	}
	for _, pedaco := range []string{"2.400", "baú inteiriço", "ver de perto"} {
		if !strings.Contains(junto, pedaco) {
			t.Errorf("a divisão comeu %q: %q", pedaco, junto)
		}
	}

	// 3. O ANTI-ECO: duas linhas na thread, cada uma com o id do provedor.
	linhas, err := s.DB.Query(ctx,
		`SELECT body, external_id FROM messages WHERE conversation_id=$1 AND author='ai' ORDER BY created_at`, conv)
	if err != nil {
		t.Fatalf("lendo a thread: %v", err)
	}
	defer linhas.Close()
	var gravadas, comID int
	for linhas.Next() {
		var body string
		var externo *string
		if err := linhas.Scan(&body, &externo); err != nil {
			t.Fatalf("scan: %v", err)
		}
		// Comparação EXATA e na ordem: o eco do webhook casa pelo body
		// idêntico. Uma linha com o texto inteiro ao lado de uma mensagem que
		// levou só um pedaço já basta para o eco não casar — e aí ele entra
		// como fala humana e assume a conversa.
		if gravadas < len(enviados) && body != enviados[gravadas] {
			t.Errorf("linha %d gravada como %q, mas o que saiu foi %q — o eco não vai casar",
				gravadas+1, body, enviados[gravadas])
		}
		gravadas++
		if externo != nil && strings.HasPrefix(*externo, "wa-") {
			comID++
		}
	}
	if gravadas != 2 {
		t.Errorf("linhas gravadas = %d, queria 2 — o eco da parte sem linha assume a conversa e cala a IA", gravadas)
	}
	if comID != 2 {
		t.Errorf("linhas com id do provedor = %d de %d — sem o id, o eco volta como fala humana", comID, gravadas)
	}
}

// Com o ritmo instantâneo (o padrão), nada muda: uma mensagem, sem digitando.
// É o que garante que o deploy não mexe em conta nenhuma.
func TestRitmoInstantaneoMantemOComportamentoAntigo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA(respostaLonga))
	conv := semeiaConversaComRitmo(t, s, "instantaneo")

	if _, err := s.Srv.RodarTurnoAgente(context.Background(), s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 1 {
		t.Errorf("envios = %d, queria 1 — o padrão não muda o comportamento de ninguém", n)
	}
	s.WhatsApp.NenhumaEm(t, "/message/presence")
}

// O risco NOVO que o ritmo cria: durante a espera entre as partes, um
// atendente pode assumir a conversa. A IA não pode continuar falando por cima
// dele — o guarda antigo só existia ANTES do turno.
func TestAtendenteQueAssumeNoMeioInterrompeAsPartes_SimulacaoComBanco(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA(respostaLonga))
	ctx := context.Background()
	conv := semeiaConversaComRitmo(t, s, "natural")

	// O atendente assume logo depois da primeira mensagem sair — a janela que
	// o ritmo cria e que antes não existia.
	s.WhatsApp.aoReceber = func(caminho string, n int) {
		if caminho == "/send/text" && n == 1 {
			mustExec(t, s.DB, `UPDATE conversations SET human=true WHERE id=$1`, conv)
		}
	}

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 1 {
		t.Errorf("envios = %d — a IA falou por cima do atendente que assumiu\n%s", n, s.WhatsApp.resumo())
	}
}

// O gatilho mensagem_enviada dispara UMA vez por turno, não uma por bolha: a
// automação avalia o que foi dito, não em quantas mensagens coube. Disparar
// por parte faria a regra do cliente rodar duas ou três vezes pelo mesmo
// turno — e uma delas manda mensagem.
func TestGatilhoDeMensagemEnviadaDisparaUmaVezPorTurno_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp(), comIA(respostaLonga))
	ctx := context.Background()
	conv := semeiaConversaComRitmo(t, s, "natural")

	mustExec(t, s.DB, `INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,'marca que respondemos','mensagem_enviada','{"trigger_type":"mensagem_enviada"}','[]',
		'[{"type":"toggle_agente","enabled":true}]')`, s.ContaID)

	if _, err := s.Srv.RodarTurnoAgente(ctx, s.ContaID, conv); err != nil {
		t.Fatalf("turno: %v", err)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 2 {
		t.Fatalf("o turno não dividiu (%d envios); o teste não prova nada assim", n)
	}

	var disparos int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE account_id=$1`, s.ContaID).Scan(&disparos); err != nil {
		t.Fatalf("lendo os runs: %v", err)
	}
	if disparos != 1 {
		t.Errorf("a automação rodou %d vezes para um turno só — dividir a resposta não pode multiplicar a regra", disparos)
	}
}

// TestInterruptoresDoRitmoPersistemPeloContrato_Aceitacao: os três interruptores
// da tela do Agente — responder fora do horário, ritmo e teto da resposta —
// chegam ao banco e voltam na leitura.
//
// O typecheck do painel garante que o NOME do campo existe (o cliente é
// gerado do contrato); o que ele não garante é que o handler grava. Esta é a
// asserção que falta: salvar e reler.
func TestInterruptoresDoRitmoPersistemPeloContrato_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	base := "/accounts/" + s.ContaID.String() + "/agent"

	status, corpo := s.fazerJSON(http.MethodPatch, base, map[string]any{
		"responder_fora_do_horario": true,
		"ritmo_resposta":            "natural",
		"max_tokens_resposta":       300,
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH: status %d — %s", status, corpo)
	}

	var agente struct {
		ResponderForaDoHorario *bool   `json:"responder_fora_do_horario"`
		RitmoResposta          *string `json:"ritmo_resposta"`
		MaxTokensResposta      *int    `json:"max_tokens_resposta"`
	}
	if err := json.Unmarshal(corpo, &agente); err != nil {
		t.Fatalf("resposta ilegível: %v", err)
	}
	if agente.ResponderForaDoHorario == nil || !*agente.ResponderForaDoHorario {
		t.Errorf("responder_fora_do_horario não voltou ligado: %s", corpo)
	}
	if agente.RitmoResposta == nil || *agente.RitmoResposta != "natural" {
		t.Errorf("ritmo_resposta = %v, queria natural", agente.RitmoResposta)
	}
	if agente.MaxTokensResposta == nil || *agente.MaxTokensResposta != 300 {
		t.Errorf("max_tokens_resposta = %v, queria 300", agente.MaxTokensResposta)
	}

	// E o GET seguinte confirma que foi para o banco, não só para a resposta.
	status, corpo = s.fazerJSON(http.MethodGet, base, nil)
	if status != http.StatusOK {
		t.Fatalf("GET: status %d", status)
	}
	if err := json.Unmarshal(corpo, &agente); err != nil {
		t.Fatalf("GET ilegível: %v", err)
	}
	if agente.RitmoResposta == nil || *agente.RitmoResposta != "natural" {
		t.Errorf("depois de reler, ritmo = %v — não persistiu", agente.RitmoResposta)
	}

	// Omitir um campo preserva o que está: quem não conhece a opção não a
	// desliga sem querer ao salvar outra coisa.
	if status, corpo = s.fazerJSON(http.MethodPatch, base, map[string]any{"temperature": 0.5}); status != http.StatusOK {
		t.Fatalf("PATCH parcial: status %d — %s", status, corpo)
	}
	if err := json.Unmarshal(corpo, &agente); err != nil {
		t.Fatalf("resposta ilegível: %v", err)
	}
	if agente.RitmoResposta == nil || *agente.RitmoResposta != "natural" {
		t.Errorf("salvar outro campo apagou o ritmo: %v", agente.RitmoResposta)
	}
}
