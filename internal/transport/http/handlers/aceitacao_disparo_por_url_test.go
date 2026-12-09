package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// A URL de automação pela borda real: o POST entra pelo router de produção
// (com o middleware que achata o form do Kommo), o handler responde, e a
// execução que roda depois é conferida no banco e no que saiu para o CRM.
// Até aqui o disparo gravava o evento, respondia 202 e nada executava — estes
// testes são a trava contra voltar a isso.

// caminhoDoDisparo é a URL de disparo da regra. Fica num lugar só porque o
// token da URL vai deixar de ser o id da regra.
func caminhoDoDisparo(regraID uuid.UUID) string {
	return "/webhooks/automation/" + regraID.String()
}

// postarDisparo chama a URL como o Kommo chama: sem autenticação, com o
// Content-Type que o chamador escolher (vazio = nenhum), e espera a execução
// em segundo plano terminar.
func postarDisparo(t *testing.T, s *suite, regraID uuid.UUID, contentType, corpo string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, s.HTTP.URL+caminhoDoDisparo(regraID), strings.NewReader(corpo))
	if err != nil {
		t.Fatalf("montando o POST: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("chamando a URL de disparo: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	s.Srv.disparosEmVoo.Wait()

	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

// regraDeDisparo grava uma regra ativa. O gatilho é lead_criado de propósito:
// a URL dispara a regra seja qual for o gatilho dela.
func regraDeDisparo(t *testing.T, s *suite, condicoes, acoes string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, s.DB, `INSERT INTO automation_rules (id, account_id, name, trigger_type, trigger_desc, conditions, actions)
		VALUES ($1,$2,'pelo Salesbot','lead_criado','{"trigger_type":"lead_criado"}',$3,$4)`,
		id, s.ContaID, condicoes, acoes)
	return id
}

type runDeTeste struct {
	Rotulo, Resultado string
	Ok                bool
}

func runsDaRegra(t *testing.T, s *suite, regraID uuid.UUID) []runDeTeste {
	t.Helper()
	linhas, err := s.DB.Query(context.Background(),
		`SELECT lead_label, result, ok FROM automation_runs WHERE rule_id=$1 ORDER BY created_at, id`, regraID)
	if err != nil {
		t.Fatalf("lendo os runs: %v", err)
	}
	defer linhas.Close()
	var out []runDeTeste
	for linhas.Next() {
		var r runDeTeste
		if err := linhas.Scan(&r.Rotulo, &r.Resultado, &r.Ok); err != nil {
			t.Fatalf("lendo um run: %v", err)
		}
		out = append(out, r)
	}
	return out
}

func execCount(t *testing.T, s *suite, regraID uuid.UUID) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(context.Background(), `SELECT exec_count FROM automation_rules WHERE id=$1`, regraID).Scan(&n); err != nil {
		t.Fatalf("lendo exec_count: %v", err)
	}
	return n
}

func eventoProcessado(t *testing.T, s *suite, eventoID string) bool {
	t.Helper()
	var processado bool
	if err := s.DB.QueryRow(context.Background(),
		`SELECT processed FROM webhook_events WHERE source='hook' AND external_id=$1`, eventoID).Scan(&processado); err != nil {
		t.Fatalf("lendo o evento %s: %v", eventoID, err)
	}
	return processado
}

func pausada(t *testing.T, s *suite, conv uuid.UUID) bool {
	t.Helper()
	var p bool
	if err := s.DB.QueryRow(context.Background(), `SELECT paused FROM conversations WHERE id=$1`, conv).Scan(&p); err != nil {
		t.Fatalf("lendo a conversa: %v", err)
	}
	return p
}

// TestDisparoPorURLAgeSobreOLeadDoCorpo_Aceitacao: cada forma que o contrato
// aceita para dizer sobre quem agir chega à mesma conversa e executa a regra —
// no corpo, dentro de data (o widget_request do Salesbot) e sem Content-Type.
func TestDisparoPorURLAgeSobreOLeadDoCorpo_Aceitacao(t *testing.T) {
	casos := []struct {
		nome, contentType, corpo string
	}{
		{"telefone em E.164 formatado", "application/json", `{"phone":"+55 83 91111-5555"}`},
		{"id da conversa", "application/json", `{"conversation_id":"{{conversa}}"}`},
		{"lead do Kommo", "application/json", `{"lead_id":"6001"}`},
		{"widget_request do Salesbot", "application/json", `{"token":"jwt.do.kommo","data":{"lead_id":"6001"},"return_url":"https://conta.kommo.com/salesbot/continuar"}`},
		{"lead_id numérico dentro de data", "application/json", `{"data":{"lead_id":6001}}`},
		{"sem Content-Type", "", `{"lead_id":"6001"}`},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			s := novaSuite(t, comHTTP())
			conv := uuid.New()
			mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'Marina','5583911115555',6001)`,
				conv, s.ContaID)
			regra := regraDeDisparo(t, s, `[]`, `[{"type":"toggle_agente","enabled":false}]`)

			status, ack := postarDisparo(t, s, regra, c.contentType, strings.ReplaceAll(c.corpo, "{{conversa}}", conv.String()))
			if status != http.StatusAccepted {
				t.Fatalf("status = %d (%v), queria 202", status, ack)
			}
			if !pausada(t, s, conv) {
				t.Error("a regra não executou: a IA da conversa devia estar pausada")
			}
			runs := runsDaRegra(t, s, regra)
			if len(runs) != 1 || runs[0].Rotulo != "Marina" || !runs[0].Ok || !strings.Contains(runs[0].Resultado, "IA pausada") {
				t.Errorf("histórico = %+v, queria um run ok de Marina com a IA pausada", runs)
			}
			if n := execCount(t, s, regra); n != 1 {
				t.Errorf("exec_count = %d, queria 1", n)
			}
			if !eventoProcessado(t, s, ack["event_id"].(string)) {
				t.Error("o evento do disparo ficou com processed = false depois de executado")
			}
		})
	}
}

// TestDisparoDoPipelineDigitalEscreveNoCardMaisAntigo_Aceitacao: o Pipeline
// Digital manda o corpo padrão do Kommo, form-encoded, com o card onde o lead
// está — aqui a cópia 6002. A conversa está vinculada ao original 6001: o
// disparo acha a conversa pelo card mais antigo do contato, e a tag pousa no
// 6001. Nenhuma escrita toca a cópia, e nenhum card é criado.
func TestDisparoDoPipelineDigitalEscreveNoCardMaisAntigo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comKommo(cenarioKommo{
		ContatoID: 501,
		Telefone:  "5583911116666",
		Leads: []leadDeTeste{
			{ID: 6001, CriadoUnix: 1_600_000_000, ContatoID: 501}, // o original
			{ID: 6002, CriadoUnix: 1_700_000_000, ContatoID: 501}, // a cópia "Autolead"
		},
	}))
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'Marina','5583911116666',6001)`,
		conv, s.ContaID)
	tag := uuid.New()
	mustExec(t, s.DB, `INSERT INTO tags (id, account_id, external_id, entity, name) VALUES ($1,$2,77,'lead','quente')`, tag, s.ContaID)
	regra := regraDeDisparo(t, s, `[]`, `[{"type":"adicionar_tag","tag_id":"`+tag.String()+`"}]`)

	status, ack := postarDisparo(t, s, regra, "application/x-www-form-urlencoded",
		"leads%5Bstatus%5D%5B0%5D%5Bid%5D=6002&leads%5Bstatus%5D%5B0%5D%5Bstatus_id%5D=42&leads%5Bstatus%5D%5B0%5D%5Bpipeline_id%5D=7&account%5Bid%5D=123")
	if status != http.StatusAccepted {
		t.Fatalf("status = %d (%v), queria 202", status, ack)
	}

	var patchNoOriginal, escritaNaCopia int
	for _, r := range s.Kommo.Todas() {
		switch {
		case r.Metodo == http.MethodPatch && r.Caminho == "/api/v4/leads/6001":
			patchNoOriginal++
		case r.Metodo != http.MethodGet && r.Caminho == "/api/v4/leads/6002":
			escritaNaCopia++
		case r.Caminho == "/api/v4/leads/complex":
			t.Errorf("o disparo criou um card no Kommo: %s %s", r.Metodo, r.Caminho)
		}
	}
	if patchNoOriginal != 1 {
		t.Errorf("PATCHes no card original 6001 = %d, queria 1; chamadas: %v", patchNoOriginal, s.Kommo.Todas())
	}
	if escritaNaCopia != 0 {
		t.Errorf("a cópia 6002 recebeu %d escrita(s) — a ação tinha que pousar no card mais antigo", escritaNaCopia)
	}
	runs := runsDaRegra(t, s, regra)
	if len(runs) != 1 || !runs[0].Ok || !strings.Contains(runs[0].Resultado, "card 6001") {
		t.Errorf("histórico = %+v, queria um run ok com a tag no card 6001", runs)
	}
}

// TestDisparoComVariosLeadsRodaUmaVezPorLead_Aceitacao: o Kommo junta os leads
// de uma movimentação em lote num POST só. Cada lead é um alvo, com a sua
// linha no histórico — inclusive o que não tem conversa aqui.
func TestDisparoComVariosLeadsRodaUmaVezPorLead_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, external_lead_id) VALUES ($1,$2,'Marina','5583911118888',6001)`,
		conv, s.ContaID)
	regra := regraDeDisparo(t, s, `[]`, `[{"type":"toggle_agente","enabled":false}]`)

	status, ack := postarDisparo(t, s, regra, "application/json",
		`{"leads":{"status":[{"id":6001,"status_id":42},{"id":9999,"status_id":42},{"id":6001,"status_id":42}]}}`)
	if status != http.StatusAccepted {
		t.Fatalf("status = %d (%v), queria 202", status, ack)
	}
	runs := runsDaRegra(t, s, regra)
	if len(runs) != 2 {
		t.Fatalf("histórico = %+v, queria 2 runs (o lead repetido conta uma vez)", runs)
	}
	var executou, semConversa bool
	for _, r := range runs {
		executou = executou || (r.Ok && r.Rotulo == "Marina")
		semConversa = semConversa || (!r.Ok && r.Rotulo == "lead 9999 do Kommo" && strings.Contains(r.Resultado, "nenhuma conversa"))
	}
	if !executou || !semConversa {
		t.Errorf("histórico = %+v, queria Marina executada e o lead 9999 sem conversa", runs)
	}
	if n := execCount(t, s, regra); n != 1 {
		t.Errorf("exec_count = %d, queria 1 — só um dos alvos executou", n)
	}
}

// TestDisparoSemAlvoRespondeO422_Aceitacao: o corpo que não diz sobre quem
// agir volta para quem configurou a chamada, com o que mandar — e nada é
// gravado, porque não há o que executar.
func TestDisparoSemAlvoRespondeO422_Aceitacao(t *testing.T) {
	casos := []struct {
		nome, corpo, code, dica string
	}{
		{"corpo vazio", ``, "disparo_sem_alvo", "lead_id"},
		{"objeto vazio", `{}`, "disparo_sem_alvo", "conversation_id"},
		{"só dados soltos", `{"data":{"origem":"salesbot"}}`, "disparo_sem_alvo", "{{lead.id}}"},
		{"placeholder do Salesbot sem substituir", `{"data":{"lead_id":"{{lead.id}}"}}`, "lead_id_invalido", "número do lead"},
		{"telefone sem DDI", `{"phone":"99999-0000"}`, "telefone_invalido", "+5511999990000"},
		{"conversa que não é UUID", `{"data":{"conversation_id":"abc"}}`, "conversation_id_invalido", "UUID"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			s := novaSuite(t, comHTTP())
			regra := regraDeDisparo(t, s, `[]`, `[{"type":"toggle_agente","enabled":false}]`)

			status, erro := postarDisparo(t, s, regra, "application/json", c.corpo)
			if status != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d (%v), queria 422", status, erro)
			}
			if erro["code"] != c.code {
				t.Errorf("code = %v, queria %s", erro["code"], c.code)
			}
			if msg, _ := erro["error"].(string); !strings.Contains(msg, c.dica) {
				t.Errorf("a mensagem não diz o que mandar (%q): %q", c.dica, msg)
			}
			var eventos int
			if err := s.DB.QueryRow(context.Background(), `SELECT count(*) FROM webhook_events WHERE account_id=$1`, s.ContaID).Scan(&eventos); err != nil {
				t.Fatalf("contando eventos: %v", err)
			}
			if eventos != 0 {
				t.Errorf("o disparo recusado gravou %d evento(s)", eventos)
			}
		})
	}
}

// TestDisparoSemConversaFicaNoHistorico_Aceitacao: o lead identificado que não
// tem conversa aqui não vira conversa nova — vira uma linha no histórico que
// diz por que nada aconteceu. O evento fecha: tentar de novo não mudaria nada.
func TestDisparoSemConversaFicaNoHistorico_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	regra := regraDeDisparo(t, s, `[]`, `[{"type":"toggle_agente","enabled":false}]`)

	status, ack := postarDisparo(t, s, regra, "application/json", `{"phone":"+5583911117777"}`)
	if status != http.StatusAccepted {
		t.Fatalf("status = %d (%v), queria 202", status, ack)
	}
	runs := runsDaRegra(t, s, regra)
	if len(runs) != 1 || runs[0].Ok || runs[0].Rotulo != "+5583911117777" ||
		!strings.Contains(runs[0].Resultado, "nenhuma conversa") || !strings.Contains(runs[0].Resultado, "não cria") {
		t.Errorf("histórico = %+v, queria uma falha dizendo que não há conversa e que nenhuma é criada", runs)
	}
	var conversas int
	if err := s.DB.QueryRow(context.Background(), `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&conversas); err != nil {
		t.Fatalf("contando conversas: %v", err)
	}
	if conversas != 0 {
		t.Errorf("o disparo criou %d conversa(s)", conversas)
	}
	if n := execCount(t, s, regra); n != 0 {
		t.Errorf("exec_count = %d, queria 0", n)
	}
	if !eventoProcessado(t, s, ack["event_id"].(string)) {
		t.Error("o evento sem conversa devia fechar — reprocessar não acharia outra coisa")
	}
}

// TestDisparoRespeitaAsCondicoesDaRegra_Aceitacao: a URL escolhe a regra no
// lugar do gatilho, mas as condições continuam filtrando — e o histórico diz
// que a regra foi chamada e não casou.
func TestDisparoRespeitaAsCondicoesDaRegra_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911119999')`, conv, s.ContaID)
	regra := regraDeDisparo(t, s, `[{"field":"nome","operator":"contains","value":"Zé"}]`,
		`[{"type":"toggle_agente","enabled":false}]`)

	status, ack := postarDisparo(t, s, regra, "application/json", `{"conversation_id":"`+conv.String()+`"}`)
	if status != http.StatusAccepted {
		t.Fatalf("status = %d (%v), queria 202", status, ack)
	}
	if pausada(t, s, conv) {
		t.Error("a regra executou com a condição falsa")
	}
	runs := runsDaRegra(t, s, regra)
	if len(runs) != 1 || runs[0].Rotulo != "Marina" || !strings.Contains(runs[0].Resultado, "condições") {
		t.Errorf("histórico = %+v, queria um run dizendo que as condições não casaram", runs)
	}
	if n := execCount(t, s, regra); n != 0 {
		t.Errorf("exec_count = %d, queria 0", n)
	}
}

// TestProcessarDisparoExecutaUmaVezSo_Aceitacao: a fila entrega ao menos uma
// vez. O mesmo evento entregue de novo depois de processado não executa; com a
// reserva de outra execução em curso, também não; com a reserva vencida (a
// execução anterior morreu no redeploy), executa.
func TestProcessarDisparoExecutaUmaVezSo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	conv := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Marina','5583911110000')`, conv, s.ContaID)
	regra := regraDeDisparo(t, s, `[]`, `[{"type":"toggle_agente","enabled":false}]`)

	status, ack := postarDisparo(t, s, regra, "application/json", `{"conversation_id":"`+conv.String()+`"}`)
	if status != http.StatusAccepted {
		t.Fatalf("status = %d (%v), queria 202", status, ack)
	}
	evento := ack["event_id"].(string)

	// 1. Reentrega depois de processado: nada.
	if err := s.Srv.ProcessarDisparoDeAutomacao(ctx, s.ContaID, evento); err != nil {
		t.Fatalf("reentrega: %v", err)
	}
	if n := len(runsDaRegra(t, s, regra)); n != 1 {
		t.Fatalf("runs depois da reentrega = %d, queria 1", n)
	}

	// 2. Evento aberto, mas reservado agora por outra execução: nada.
	mustExec(t, s.DB, `UPDATE webhook_events SET processed=false, payload=jsonb_set(payload,'{tomado_em}',to_jsonb(now()))
		WHERE source='hook' AND external_id=$1`, evento)
	if err := s.Srv.ProcessarDisparoDeAutomacao(ctx, s.ContaID, evento); err != nil {
		t.Fatalf("entrega concorrente: %v", err)
	}
	if n := len(runsDaRegra(t, s, regra)); n != 1 {
		t.Fatalf("runs com a reserva de outra execução = %d, queria 1", n)
	}

	// 3. Reserva vencida: a execução anterior morreu, esta retoma e fecha.
	mustExec(t, s.DB, `UPDATE webhook_events SET payload=jsonb_set(payload,'{tomado_em}',to_jsonb(now() - interval '31 minutes'))
		WHERE source='hook' AND external_id=$1`, evento)
	if err := s.Srv.ProcessarDisparoDeAutomacao(ctx, s.ContaID, evento); err != nil {
		t.Fatalf("retomada: %v", err)
	}
	if n := len(runsDaRegra(t, s, regra)); n != 2 {
		t.Fatalf("runs depois da retomada = %d, queria 2", n)
	}
	if !eventoProcessado(t, s, evento) {
		t.Error("a retomada não fechou o evento")
	}
}

// TestMensagemDoDisparoNaoSaiDuasVezes_Aceitacao: a execução que morre depois
// de pôr as mensagens na fila, e antes de registrar o disparo, é retomada por
// inteiro. A mensagem ao lead é a ação que não pode repetir — a chave do
// disparo faz a retomada cair nas mesmas linhas da fila. As duas mensagens da
// regra são duas linhas: a chave é por ação, não por regra.
func TestMensagemDoDisparoNaoSaiDuasVezes_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Marina", "5583911112222")
	regra := regraDeDisparo(t, s, `[]`, `[
		{"type":"enviar_mensagem","text":"Oi {{nome}}, recebemos seu pedido."},
		{"type":"enviar_mensagem","text":"Em instantes um consultor fala com você."}]`)

	status, ack := postarDisparo(t, s, regra, "application/json", `{"conversation_id":"`+conv.String()+`"}`)
	if status != http.StatusAccepted {
		t.Fatalf("status = %d (%v), queria 202", status, ack)
	}
	evento := ack["event_id"].(string)

	contarEnvios := func() int {
		var n int
		if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM envios_automaticos WHERE account_id=$1`, s.ContaID).Scan(&n); err != nil {
			t.Fatalf("contando envios: %v", err)
		}
		return n
	}
	if n := contarEnvios(); n != 2 {
		t.Fatalf("envios na fila = %d, queria 2 (uma linha por mensagem da regra); histórico: %+v", n, runsDaRegra(t, s, regra))
	}

	// A execução "morreu" depois de enfileirar: sem razão anti-duplicata, sem
	// evento fechado, com a reserva vencida.
	mustExec(t, s.DB, `DELETE FROM automation_dispatches WHERE account_id=$1`, s.ContaID)
	mustExec(t, s.DB, `UPDATE webhook_events SET processed=false,
		payload=jsonb_set(payload,'{tomado_em}',to_jsonb(now() - interval '31 minutes'))
		WHERE source='hook' AND external_id=$1`, evento)
	if err := s.Srv.ProcessarDisparoDeAutomacao(ctx, s.ContaID, evento); err != nil {
		t.Fatalf("retomada: %v", err)
	}

	if n := contarEnvios(); n != 2 {
		t.Errorf("envios na fila depois da retomada = %d, queria 2 — as mensagens sairiam duas vezes", n)
	}
	runs := runsDaRegra(t, s, regra)
	if len(runs) != 2 || !strings.Contains(runs[1].Resultado, "já estava na fila") {
		t.Errorf("histórico = %+v, queria a retomada dizendo que a mensagem já estava na fila", runs)
	}
}
