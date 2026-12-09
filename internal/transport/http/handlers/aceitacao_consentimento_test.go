package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func consentimentoNaAPI(t *testing.T, s *suite, conv uuid.UUID) (string, string) {
	t.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/leads/"+conv.String(), nil)
	if st != http.StatusOK {
		t.Fatalf("GET lead: %d — %s", st, corpo)
	}
	var l struct {
		Consent string  `json:"consent"`
		Source  *string `json:"consent_source"`
	}
	_ = json.Unmarshal(corpo, &l)
	origem := ""
	if l.Source != nil {
		origem = *l.Source
	}
	return l.Consent, origem
}

func tentarEnfileirar(s *suite, conv uuid.UUID, t *testing.T) error {
	t.Helper()
	_, err := s.Srv.enfileirarEnvio(context.Background(), s.ContaID, EnvioAutomatico{
		Conversa: buscarConv(t, s.DB, conv), Origem: "automacao", Chave: "consent:" + uuid.NewString(), Texto: "oi",
	}, time.Now())
	return err
}

// TestConsentimentoTravaAMensagemProativa_Aceitacao: mensagem que puxa
// conversa só sai para quem autorizou — quem já escreveu, quem a planilha
// declarou autorizado, quem o cadastro marcou. Os outros ficam de fora, e a
// cadência e a automação dizem por quê.
func TestConsentimentoTravaAMensagemProativa_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	conta := s.ContaID.String()

	// Nunca escreveu, nada marcado.
	frio := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Frio','5583900060001')`, frio, s.ContaID)
	if c, _ := consentimentoNaAPI(t, s, frio); c != "not_authorized" {
		t.Errorf("consentimento de quem nunca escreveu = %q", c)
	}
	if err := tentarEnfileirar(s, frio, t); !errors.Is(err, ErrSemAutorizacao) {
		t.Errorf("proativa para quem não autorizou entrou na fila: %v", err)
	}
	// A automação diz o motivo na execução…
	res, ok := s.Srv.executarAcao(ctx, s.ContaID, buscarConv(t, s.DB, frio), nil,
		acaoDoContrato(t, map[string]any{"type": "enviar_mensagem", "text": "oi"}))
	if ok || !strings.Contains(res, "não autorizou") {
		t.Errorf("automação para quem não autorizou = %v %q", ok, res)
	}
	// …e a cadência encerra a inscrição com o motivo.
	cad := uuid.New()
	mustExec(t, s.DB, `INSERT INTO followup_cadences (id, account_id, name) VALUES ($1,$2,'Reengajar')`, cad, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO followup_steps (cadence_id, sort, wait_minutes, message_template) VALUES ($1,0,0,'oi')`, cad)
	mustExec(t, s.DB, `INSERT INTO followup_enrollments (account_id, cadence_id, conversation_id, next_run_at) VALUES ($1,$2,$3, now() - interval '1 minute')`, s.ContaID, cad, frio)
	if _, err := s.Srv.RodarTickCadencia(ctx, s.ContaID); err != nil {
		t.Fatal(err)
	}
	var status, motivo string
	_ = s.DB.QueryRow(ctx, `SELECT status, stop_reason FROM followup_enrollments WHERE conversation_id=$1`, frio).Scan(&status, &motivo)
	if status != "stopped" || motivo != "not_authorized" {
		t.Errorf("inscrição de quem não autorizou = %s/%s; queria stopped/not_authorized", status, motivo)
	}
	if n := filaDaConta(t, s); n != 0 {
		t.Errorf("algo entrou na fila para quem não autorizou: %d", n)
	}

	// Escreveu antes: autorizou conversando.
	conversou := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone) VALUES ($1,$2,'Conversou','5583900060002')`, conversou, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','oi', now() - interval '3 days')`, s.ContaID, conversou)
	if c, o := consentimentoNaAPI(t, s, conversou); c != "authorized" || o != "conversa" {
		t.Errorf("quem escreveu = %q/%q", c, o)
	}
	if err := tentarEnfileirar(s, conversou, t); err != nil {
		t.Errorf("proativa para quem já conversou foi recusada: %v", err)
	}

	// Cadastro com a caixa marcada; depois desmarcada.
	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/leads", map[string]any{"phone": "83 90006-0003", "contact_opt_in": true})
	if st != http.StatusCreated {
		t.Fatalf("cadastrar: %d — %s", st, corpo)
	}
	var novo struct{ ID uuid.UUID }
	_ = json.Unmarshal(corpo, &novo)
	if c, o := consentimentoNaAPI(t, s, novo.ID); c != "authorized" || o != "cadastro" {
		t.Errorf("cadastro autorizado = %q/%q", c, o)
	}
	if err := tentarEnfileirar(s, novo.ID, t); err != nil {
		t.Errorf("proativa para cadastro autorizado foi recusada: %v", err)
	}
	// A autorização é retirada enquanto a mensagem espera a vez: na hora de
	// enviar, a conferência de novo a cancela.
	if st, corpo := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/leads/"+novo.ID.String(), map[string]any{"contact_opt_in": false}); st != http.StatusOK {
		t.Fatalf("desmarcar: %d — %s", st, corpo)
	}
	if c, _ := consentimentoNaAPI(t, s, novo.ID); c != "not_authorized" {
		t.Errorf("depois de desmarcar = %q", c)
	}
	esvaziarFila(t, s, quintaDezHoras)
	var st2, mot2 string
	_ = s.DB.QueryRow(ctx, `SELECT status, motivo FROM envios_automaticos WHERE conversation_id=$1`, novo.ID).Scan(&st2, &mot2)
	if st2 != "cancelado" || !strings.Contains(mot2, "não autorizou") {
		t.Errorf("proativa de quem deixou de autorizar = %s (%s); queria cancelado", st2, mot2)
	}

	// Planilha declarada autorizada.
	id, _ := prepararImportacao(t, s, []byte("Nome;Celular\nLista;83 90006-0004\n"))
	var mapping []map[string]any
	mapping = append(mapping, map[string]any{"column_index": 0, "target": map[string]any{"kind": "name"}},
		map[string]any{"column_index": 1, "target": map[string]any{"kind": "phone"}})
	st, corpo = s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/lead-imports/"+id+"/mapping",
		map[string]any{"mapping": mapping, "options": map[string]any{"contacts_opted_in": true}})
	if st != http.StatusOK {
		t.Fatalf("mapping: %d — %s", st, corpo)
	}
	var previa struct {
		Import struct {
			PlanHash string `json:"plan_hash"`
		} `json:"import"`
	}
	_ = json.Unmarshal(corpo, &previa)
	if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/lead-imports/"+id+"/execute", map[string]any{"plan_hash": previa.Import.PlanHash}); st != http.StatusAccepted {
		t.Fatalf("execute: %d — %s", st, corpo)
	}
	esperarImportacao(t, s, id)
	var lista uuid.UUID
	if err := s.DB.QueryRow(ctx, `SELECT id FROM conversations WHERE account_id=$1 AND phone='5583900060004'`, s.ContaID).Scan(&lista); err != nil {
		t.Fatalf("lead da planilha: %v", err)
	}
	if c, o := consentimentoNaAPI(t, s, lista); c != "authorized" || o != "planilha" {
		t.Errorf("lead de planilha autorizada = %q/%q", c, o)
	}
}

// TestOptoutValeAteOLeadEscreverDeNovo_Aceitacao: a palavra de parar tira o
// lead de toda mensagem automática — até resposta — e cancela o que esperava a
// vez; quando ele volta a escrever, a conversa volta a valer.
func TestOptoutValeAteOLeadEscreverDeNovo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','')`, s.ContaID)

	conv := novaConversaDeTeste(t, s, "Rita", "5583900070001")
	mustExec(t, s.DB, `UPDATE conversations SET chat_id='5583900070001@s.whatsapp.net' WHERE id=$1`, conv)
	enfileirar(t, s, conv, "promoção da semana", quintaDezHoras)

	leadEscreve(t, s, "5583900070001@s.whatsapp.net", "Rita", "parar", false)
	if c, _ := consentimentoNaAPI(t, s, conv); c != "opted_out" {
		t.Fatalf("depois de 'parar' = %q, queria opted_out", c)
	}
	var cancelados int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM envios_automaticos WHERE conversation_id=$1 AND status='cancelado'`, conv).Scan(&cancelados)
	if cancelados != 1 || filaDaConta(t, s) != 0 {
		t.Errorf("o que esperava a vez não foi cancelado: %d cancelados, %d na fila", cancelados, filaDaConta(t, s))
	}
	if err := tentarEnfileirar(s, conv, t); !errors.Is(err, ErrPediuParaParar) {
		t.Errorf("mensagem automática para quem pediu para parar entrou na fila: %v", err)
	}

	leadEscreve(t, s, "5583900070001@s.whatsapp.net", "Rita", "oi, voltei, ainda tem a promoção?", false)
	if c, _ := consentimentoNaAPI(t, s, conv); c != "authorized" {
		t.Errorf("depois de escrever de novo = %q, queria authorized", c)
	}
	if err := tentarEnfileirar(s, conv, t); err != nil {
		t.Errorf("depois de o lead voltar, a resposta foi recusada: %v", err)
	}
}
