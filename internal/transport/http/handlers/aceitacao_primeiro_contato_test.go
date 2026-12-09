package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// leadEscreve entrega ao motor a mensagem de um lead, como o webhook do uazapi
// entregaria. O id externo leva a conta: é UNIQUE global no schema.
func leadEscreve(t *testing.T, s *suite, jid, nome, texto string, deNos bool) {
	t.Helper()
	corpo, _ := json.Marshal(map[string]any{
		"EventType": "messages",
		"message": map[string]any{
			"id":               "wamid-" + s.ContaID.String()[:8] + "-" + uuid.NewString()[:8],
			"sender":           jid,
			"senderName":       nome,
			"messageType":      "text",
			"text":             texto,
			"fromMe":           deNos,
			"messageTimestamp": time.Now().UnixMilli(),
		},
	})
	var p gen.WebhookPayload
	_ = json.Unmarshal(corpo, &p)
	if _, err := s.Srv.ProcessarEventoWhatsApp(context.Background(), s.ContaID, p); err != nil {
		t.Fatalf("ingestão: %v", err)
	}
}

// importarUmLead passa a planilha pelo caminho do painel até o fim da execução
// e devolve a conversa criada.
func importarUmLead(t *testing.T, s *suite, planilha string) uuid.UUID {
	t.Helper()
	id, plano := prepararImportacao(t, s, cp1252(planilha))
	if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/lead-imports/"+id+"/execute",
		map[string]any{"plan_hash": plano}); st != http.StatusAccepted {
		t.Fatalf("execute: %d — %s", st, corpo)
	}
	if e := esperarImportacao(t, s, id); e.Status != "done" || e.Counters.Created != 1 {
		t.Fatalf("importação = %+v", e)
	}
	var conv uuid.UUID
	if err := s.DB.QueryRow(context.Background(), `SELECT conversation_id FROM imported_leads WHERE account_id=$1`, s.ContaID).Scan(&conv); err != nil {
		t.Fatalf("lead importado: %v", err)
	}
	return conv
}

type estadoDoImportado struct {
	Nome, Fone, Funil, Etapa string
	Lead                     *int64
	Responsavel              *uuid.UUID
	PrimeiroContato          *time.Time
	CardStatus               string
	Tentativas               int
	Conversas, Mensagens     int
}

func lerImportado(t *testing.T, s *suite, conv uuid.UUID) estadoDoImportado {
	t.Helper()
	ctx := context.Background()
	var e estadoDoImportado
	if err := s.DB.QueryRow(ctx, `
		SELECT c.name, c.phone, c.funnel, c.stage, c.external_lead_id, c.assignee_user_id,
		       li.first_contact_at, li.card_status, li.card_attempts
		FROM conversations c JOIN imported_leads li ON li.conversation_id = c.id
		WHERE c.id = $1`, conv).Scan(&e.Nome, &e.Fone, &e.Funil, &e.Etapa, &e.Lead, &e.Responsavel,
		&e.PrimeiroContato, &e.CardStatus, &e.Tentativas); err != nil {
		t.Fatalf("ler o importado: %v", err)
	}
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&e.Conversas)
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1`, conv).Scan(&e.Mensagens)
	return e
}

// catalogoKommoDeTeste é o espelho local de um CRM com um funil e duas etapas.
func catalogoKommoDeTeste(t *testing.T, s *suite) {
	t.Helper()
	funil := uuid.New()
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, name, external_id) VALUES ($1,$2,'Vendas',9000)`, funil, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, external_id, sort) VALUES ($1,$2,$3,'Proposta',142001,1)`, uuid.New(), s.ContaID, funil)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, external_id, sort) VALUES ($1,$2,$3,'Visita',142002,2)`, uuid.New(), s.ContaID, funil)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, enums, external_id) VALUES ($1,$2,'lead','Tipo de imóvel','select','["Casa","Apartamento"]',501)`, uuid.New(), s.ContaID)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, external_id) VALUES ($1,$2,'lead','Bairro','text',502)`, uuid.New(), s.ContaID)
	// Campo só do painel: não existe no Kommo, nunca vai para o card.
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type) VALUES ($1,$2,'lead','Observação','text')`, uuid.New(), s.ContaID)
}

// TestPrimeiroContatoAbreCardNaEtapaDaPlanilha_Aceitacao: nenhum card no dia
// da importação; quando o lead escreve (sem o nono dígito), UM card nasce na
// etapa da planilha com os campos, e a conversa adota a grafia e o nome do
// WhatsApp.
func TestPrimeiroContatoAbreCardNaEtapaDaPlanilha_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comKommo(cenarioKommo{}))
	catalogoKommoDeTeste(t, s)

	conv := importarUmLead(t, s, "Celular;Etapa;Imóvel;Bairro;Observação\n31 98888-7777;Proposta;Casa;Centro;liga à tarde\n")
	if e := lerImportado(t, s, conv); e.CardStatus != "pending" || e.Lead != nil {
		t.Fatalf("depois de importar: card %s, lead %v; queria pending e sem card", e.CardStatus, e.Lead)
	}
	s.Kommo.NenhumaEm(t, "/api/v4/leads/complex")

	leadEscreve(t, s, "553188887777@s.whatsapp.net", "Paula", "oi, vi o anúncio", false)

	e := lerImportado(t, s, conv)
	if e.Conversas != 1 || e.Mensagens != 1 {
		t.Fatalf("%d conversas, %d mensagens no lead; queria a mensagem no lead importado, sem conversa nova", e.Conversas, e.Mensagens)
	}
	if e.PrimeiroContato == nil || e.CardStatus != "done" || e.Lead == nil || *e.Lead != 7700001 {
		t.Errorf("depois de escrever: primeiro contato %v, card %s, lead %v", e.PrimeiroContato, e.CardStatus, e.Lead)
	}
	if e.Fone != "553188887777" || e.Nome != "Paula" {
		t.Errorf("conversa = %q %q; queria a grafia do WhatsApp e o nome dele (a planilha não tinha nome)", e.Fone, e.Nome)
	}
	if e.Funil != "Vendas" || e.Etapa != "Proposta" {
		t.Errorf("etapa = %s/%s, queria Vendas/Proposta", e.Funil, e.Etapa)
	}
	pedido := string(s.Kommo.UmaEm(t, "/api/v4/leads/complex").Corpo)
	for _, trecho := range []string{`"pipeline_id":9000`, `"status_id":142001`,
		`{"field_id":501,"values":[{"value":"Casa"}]}`, `{"field_id":502,"values":[{"value":"Centro"}]}`} {
		if !strings.Contains(pedido, trecho) {
			t.Errorf("o card não levou %s:\n%s", trecho, pedido)
		}
	}
	if strings.Contains(pedido, "liga à tarde") {
		t.Errorf("campo só do painel foi para o Kommo:\n%s", pedido)
	}

	// Segunda mensagem: nada de card novo.
	leadEscreve(t, s, "553188887777@s.whatsapp.net", "Paula", "ainda está disponível?", false)
	if n := len(s.Kommo.Em("/api/v4/leads/complex")); n != 1 {
		t.Errorf("a segunda mensagem abriu outro card: %d pedidos", n)
	}

	// Agora é conversa de verdade: aparece no inbox padrão.
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/conversations?imported_waiting=false", nil)
	if st != http.StatusOK || !strings.Contains(string(corpo), conv.String()) {
		t.Errorf("o lead que escreveu não apareceu no inbox: %d — %s", st, corpo)
	}
}

// TestPrimeiroContatoVinculaCardExistente_Aceitacao: o número já tem card no
// Kommo. Nada de card novo; o existente é vinculado, NÃO é movido, recebe só o
// campo que estava vazio, e a conversa adota a etapa dele. O nome da planilha
// fica (só o nome provisório dá lugar ao do WhatsApp).
func TestPrimeiroContatoVinculaCardExistente_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comKommo(cenarioKommo{
		ContatoID: 55, Telefone: "5531988887777",
		Leads: []leadDeTeste{{ID: 6621392, CriadoUnix: 1000, EtapaExterna: 142002, FunilExterno: 9000,
			Campos: map[int64]string{501: "Apartamento"}}},
	}))
	catalogoKommoDeTeste(t, s)

	conv := importarUmLead(t, s, "Nome;Celular;Etapa;Imóvel;Bairro\nPaula Souza;31 98888-7777;Proposta;Casa;Centro\n")
	leadEscreve(t, s, "5531988887777@s.whatsapp.net", "Paulinha", "oi", false)

	e := lerImportado(t, s, conv)
	if e.Lead == nil || *e.Lead != 6621392 || e.CardStatus != "done" {
		t.Fatalf("card = %v (%s), queria o existente 6621392", e.Lead, e.CardStatus)
	}
	s.Kommo.NenhumaEm(t, "/api/v4/leads/complex")
	if e.Etapa != "Visita" {
		t.Errorf("etapa = %q, queria a do card (Visita)", e.Etapa)
	}
	if e.Nome != "Paula Souza" {
		t.Errorf("nome = %q, queria o da planilha", e.Nome)
	}
	var patches []string
	for _, r := range s.Kommo.Em("/api/v4/leads/6621392") {
		if r.Metodo == http.MethodPatch {
			patches = append(patches, string(r.Corpo))
		}
	}
	tudo := strings.Join(patches, "\n")
	if len(patches) != 1 || !strings.Contains(tudo, `"field_id":502`) || strings.Contains(tudo, `"field_id":501`) || strings.Contains(tudo, "status_id") {
		t.Errorf("escritas no card existente = %v; queria só o Bairro (vazio lá), sem tocar no Tipo de imóvel nem mover", patches)
	}
}

// TestPrimeiroContatoCardRecusadoCaiParaOSimples_Aceitacao: o Kommo recusa o
// card completo (um valor que ele não aceita). O lead não fica sem card: abre
// o simples, põe na etapa e manda os campos um a um.
func TestPrimeiroContatoCardRecusadoCaiParaOSimples_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comKommo(cenarioKommo{RecusarCardCompleto: true}))
	catalogoKommoDeTeste(t, s)

	conv := importarUmLead(t, s, "Nome;Celular;Etapa;Imóvel\nPaula;31 98888-7777;Proposta;Casa\n")
	leadEscreve(t, s, "5531988887777@s.whatsapp.net", "Paula", "oi", false)

	e := lerImportado(t, s, conv)
	if e.Lead == nil || *e.Lead != 7700001 || e.CardStatus != "done" {
		t.Fatalf("card = %v (%s)", e.Lead, e.CardStatus)
	}
	if n := len(s.Kommo.Em("/api/v4/leads/complex")); n != 2 {
		t.Errorf("pedidos de card = %d, queria 2 (o completo recusado e o simples)", n)
	}
	var patches []string
	for _, r := range s.Kommo.Em("/api/v4/leads/7700001") {
		if r.Metodo == http.MethodPatch {
			patches = append(patches, string(r.Corpo))
		}
	}
	tudo := strings.Join(patches, "\n")
	if !strings.Contains(tudo, `"status_id":142001`) || !strings.Contains(tudo, `"field_id":501`) {
		t.Errorf("depois do simples: %v; queria mover para Proposta e preencher o Tipo de imóvel", patches)
	}
	if e.Etapa != "Proposta" {
		t.Errorf("etapa = %q", e.Etapa)
	}
}

// TestPrimeiroContatoTentaOCardNoMaximoCincoVezes_Aceitacao: o que impede o
// card (aqui, o número passou a ser da equipe) não é martelado a cada mensagem.
// E mensagem NOSSA não conta como primeiro contato.
func TestPrimeiroContatoTentaOCardNoMaximoCincoVezes_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comKommo(cenarioKommo{}))
	catalogoKommoDeTeste(t, s)
	conv := importarUmLead(t, s, "Nome;Celular\nPaula;31 98888-7777\n")

	leadEscreve(t, s, "5531988887777@s.whatsapp.net", "", "bom dia, Paula!", true)
	if e := lerImportado(t, s, conv); e.PrimeiroContato != nil {
		t.Fatal("mensagem nossa marcou o primeiro contato do lead")
	}

	mustExec(t, s.DB, `INSERT INTO digest_recipients (account_id, name, phone) VALUES ($1,'Paula da equipe','5531988887777')`, s.ContaID)
	for range 7 {
		leadEscreve(t, s, "5531988887777@s.whatsapp.net", "Paula", "oi", false)
	}
	e := lerImportado(t, s, conv)
	if e.PrimeiroContato == nil || e.CardStatus != "failed" || e.Tentativas != 5 {
		t.Errorf("depois de 7 mensagens: primeiro contato %v, card %s, %d tentativas; queria failed com 5", e.PrimeiroContato, e.CardStatus, e.Tentativas)
	}
	s.Kommo.NenhumaEm(t, "/api/v4/leads/complex")
}

// TestPrimeiroContatoContaSolo_Aceitacao: sem Kommo, o primeiro contato só
// acorda o lead — e o rodízio dá dono a quem veio sem responsável.
func TestPrimeiroContatoContaSolo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	ana := uuid.New()
	t.Cleanup(func() {
		_, _ = s.DB.Exec(ctx, `UPDATE conversations SET assignee_user_id = NULL WHERE account_id=$1`, s.ContaID)
		_, _ = s.DB.Exec(ctx, `DELETE FROM account_members WHERE user_id=$1`, ana)
		_, _ = s.DB.Exec(ctx, `DELETE FROM users WHERE id=$1`, ana)
	})
	mustExec(t, s.DB, `INSERT INTO users (id, email, name, password_hash) VALUES ($1,$2,'Ana','x')`, ana, "ana-"+ana.String()[:8]+"@solo.teste")
	mustExec(t, s.DB, `INSERT INTO account_members (account_id, user_id, role) VALUES ($1,$2,'operator')`, s.ContaID, ana)
	if st, corpo := s.fazerJSON(http.MethodPut, "/accounts/"+s.ContaID.String()+"/assignment/config",
		map[string]any{"enabled": true, "participants": []string{ana.String()}}); st != http.StatusOK {
		t.Fatalf("rodízio: %d — %s", st, corpo)
	}

	conv := importarUmLead(t, s, "Celular\n31 98888-7777\n")
	if e := lerImportado(t, s, conv); e.CardStatus != "no_kommo" || e.Responsavel != nil {
		t.Fatalf("depois de importar: card %s, responsável %v", e.CardStatus, e.Responsavel)
	}

	leadEscreve(t, s, "553188887777@s.whatsapp.net", "Paula", "oi", false)
	e := lerImportado(t, s, conv)
	if e.PrimeiroContato == nil || e.CardStatus != "no_kommo" || e.Tentativas != 0 {
		t.Errorf("solo depois de escrever: primeiro contato %v, card %s, %d tentativas", e.PrimeiroContato, e.CardStatus, e.Tentativas)
	}
	if e.Nome != "Paula" || e.Fone != "553188887777" {
		t.Errorf("conversa = %q %q", e.Nome, e.Fone)
	}
	if e.Responsavel == nil || *e.Responsavel != ana {
		t.Errorf("responsável = %v, queria a Ana (única no rodízio)", e.Responsavel)
	}
}
