package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// catalogoDoCadastro: um funil com duas etapas, um campo de lead e um de
// contato, e um número da equipe.
type catalogoDoCadastro struct {
	novo, proposta, imovel, cpf uuid.UUID
}

func prepararCatalogoDoCadastro(t *testing.T, s *suite) catalogoDoCadastro {
	t.Helper()
	c := catalogoDoCadastro{novo: uuid.New(), proposta: uuid.New(), imovel: uuid.New(), cpf: uuid.New()}
	funil := uuid.New()
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, name) VALUES ($1,$2,'Vendas')`, funil, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, sort) VALUES ($1,$2,$3,'Novo',1)`, c.novo, s.ContaID, funil)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name, sort) VALUES ($1,$2,$3,'Proposta',2)`, c.proposta, s.ContaID, funil)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, enums) VALUES ($1,$2,'lead','Tipo de imóvel','select','["Casa","Apartamento"]')`, c.imovel, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type) VALUES ($1,$2,'contact','CPF','text')`, c.cpf, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO digest_recipients (account_id, name, phone) VALUES ($1,'Gerente','5583999990000')`, s.ContaID)
	return c
}

type leadLido struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Phone       string    `json:"phone"`
	Email       *string   `json:"email"`
	StageID     *string   `json:"stage_id"`
	StageLabel  *string   `json:"stage_label"`
	Assignee    *string   `json:"assignee_user_id"`
	Origin      string    `json:"origin"`
	Waiting     bool      `json:"waiting_first_contact"`
	HasMessages bool      `json:"has_messages"`
	Fields      []struct {
		FieldID  string  `json:"field_id"`
		Value    *string `json:"value"`
		FilledBy *string `json:"filled_by"`
	} `json:"fields"`
}

func (l leadLido) valor(campo uuid.UUID) string {
	for _, f := range l.Fields {
		if f.FieldID == campo.String() && f.Value != nil {
			return *f.Value
		}
	}
	return ""
}

type erroLido struct {
	Error   string            `json:"error"`
	Code    string            `json:"code"`
	Details map[string]string `json:"details"`
}

func lerJSON[T any](t *testing.T, corpo []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(corpo, &v); err != nil {
		t.Fatalf("resposta ilegível: %v — %s", err, corpo)
	}
	return v
}

// TestCadastroDeLead_Aceitacao: cadastrar à mão normaliza o telefone, entra na
// etapa de entrada com a origem certa, fica fora do inbox até escrever — e o
// que nunca pode virar lead (número repetido, sem DDD, da equipe, campo com
// valor que não serve) é recusado antes de gravar qualquer coisa.
func TestCadastroDeLead_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	ctx := context.Background()
	conta := s.ContaID.String()
	cat := prepararCatalogoDoCadastro(t, s)
	caminho := "/accounts/" + conta + "/leads"

	st, corpo := s.fazerJSON(http.MethodPost, caminho, map[string]any{
		"name": "Ana", "phone": "(31) 98888-7777", "email": " Ana@Empresa.com.br ",
		"fields": []map[string]any{{"field_id": cat.imovel, "value": "casa"}},
	})
	if st != http.StatusCreated {
		t.Fatalf("cadastrar: %d — %s", st, corpo)
	}
	ana := lerJSON[leadLido](t, corpo)
	if ana.Phone != "5531988887777" || ana.Email == nil || *ana.Email != "ana@empresa.com.br" {
		t.Errorf("telefone/e-mail = %q %v; queria o canônico e o e-mail limpo", ana.Phone, ana.Email)
	}
	if ana.StageLabel == nil || *ana.StageLabel != "Novo" || ana.StageID == nil || *ana.StageID != cat.novo.String() {
		t.Errorf("etapa = %v %v; queria a entrada do funil", ana.StageLabel, ana.StageID)
	}
	if ana.Origin != "manual" || !ana.Waiting || ana.HasMessages {
		t.Errorf("origem %s, aguardando %v, mensagens %v; queria manual, aguardando e sem mensagens", ana.Origin, ana.Waiting, ana.HasMessages)
	}
	if ana.valor(cat.imovel) != "Casa" {
		t.Errorf("campo = %q; queria a opção como está no catálogo (Casa)", ana.valor(cat.imovel))
	}
	var origem, cardStatus string
	var importacao *uuid.UUID
	if err := s.DB.QueryRow(ctx, `SELECT origin, card_status, import_id FROM imported_leads WHERE conversation_id=$1`, ana.ID).Scan(&origem, &cardStatus, &importacao); err != nil {
		t.Fatalf("marca do lead cadastrado: %v", err)
	}
	if origem != "manual" || cardStatus != "no_kommo" || importacao != nil {
		t.Errorf("marca = %s/%s/%v", origem, cardStatus, importacao)
	}

	recusa := func(corpoPedido map[string]any, status int, code string) erroLido {
		t.Helper()
		st, corpo := s.fazerJSON(http.MethodPost, caminho, corpoPedido)
		e := lerJSON[erroLido](t, corpo)
		if st != status || e.Code != code {
			t.Errorf("%v → %d %s (%s); queria %d %s", corpoPedido, st, e.Code, e.Error, status, code)
		}
		return e
	}
	if e := recusa(map[string]any{"phone": "31 8888-7777"}, http.StatusConflict, "lead_ja_existe"); e.Details["id"] != ana.ID.String() {
		t.Errorf("o 409 devia apontar a Ana, apontou %v", e.Details)
	}
	if e := recusa(map[string]any{"phone": "98888-7777"}, http.StatusUnprocessableEntity, "cadastro_invalido"); !strings.Contains(e.Error, "DDD") {
		t.Errorf("sem DDD devia pedir o DDD: %q", e.Error)
	}
	recusa(map[string]any{"phone": "83 99999-0000"}, http.StatusUnprocessableEntity, "numero_da_equipe")
	recusa(map[string]any{"phone": "83 97777-1111", "email": "ana arroba empresa"}, http.StatusUnprocessableEntity, "cadastro_invalido")
	if e := recusa(map[string]any{"phone": "83 97777-1111", "fields": []map[string]any{{"field_id": cat.imovel, "value": "Sítio"}}},
		http.StatusUnprocessableEntity, "campo_invalido"); e.Details[cat.imovel.String()] == "" {
		t.Errorf("o erro devia marcar o campo: %v", e.Details)
	}
	recusa(map[string]any{"phone": "83 97777-1111", "fields": []map[string]any{{"field_id": cat.cpf, "value": "123"}}},
		http.StatusNotFound, "not_found")
	var conversas int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE account_id=$1`, s.ContaID).Scan(&conversas)
	if conversas != 1 {
		t.Errorf("recusas criaram lead: %d conversas", conversas)
	}

	// Com etapa e responsável escolhidos.
	st, corpo = s.fazerJSON(http.MethodPost, caminho, map[string]any{
		"phone": "83 97777-1111", "stage_id": cat.proposta, "assignee_user_id": s.UsuarioID,
	})
	if st != http.StatusCreated {
		t.Fatalf("cadastrar o segundo: %d — %s", st, corpo)
	}
	bia := lerJSON[leadLido](t, corpo)
	if bia.Name != "5583977771111" || bia.StageLabel == nil || *bia.StageLabel != "Proposta" || bia.Assignee == nil || *bia.Assignee != s.UsuarioID.String() {
		t.Errorf("segundo lead = %+v", bia)
	}

	// Lista, busca e filtros vão ao servidor.
	listar := func(filtro string) []leadLido {
		t.Helper()
		st, corpo := s.fazerJSON(http.MethodGet, caminho+filtro, nil)
		if st != http.StatusOK {
			t.Fatalf("listar%s: %d — %s", filtro, st, corpo)
		}
		return lerJSON[struct {
			Items []leadLido `json:"items"`
			Total int        `json:"total"`
		}](t, corpo).Items
	}
	casos := map[string]int{
		"": 2, "?q=ana": 1, "?q=98888": 1, "?q=EMPRESA.com": 1, "?q=zé": 0,
		"?stage_id=" + cat.proposta.String(): 1, "?unassigned=true": 1,
		"?assignee_user_id=" + s.UsuarioID.String(): 1, "?origin=manual": 2, "?origin=whatsapp": 0,
	}
	for filtro, queria := range casos {
		if got := len(listar(filtro)); got != queria {
			t.Errorf("GET /leads%s = %d, queria %d", filtro, got, queria)
		}
	}

	// Até escrever, fica fora do inbox.
	st, corpo = s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/conversations?imported_waiting=false", nil)
	if st != http.StatusOK || strings.Contains(string(corpo), ana.ID.String()) {
		t.Errorf("lead cadastrado apareceu no inbox antes de escrever: %d", st)
	}

	// Quem só lê não cadastra.
	mustExec(t, s.DB, `UPDATE account_members SET role='viewer' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
	if st, _ := s.fazerJSON(http.MethodPost, caminho, map[string]any{"phone": "83 96666-2222"}); st != http.StatusForbidden {
		t.Errorf("leitor cadastrou: %d", st)
	}
	if st, _ := s.fazerJSON(http.MethodGet, caminho, nil); st != http.StatusOK {
		t.Errorf("leitor não consegue ver a lista: %d", st)
	}
}

// TestEdicaoDeLead_Aceitacao: só muda o que vier; o telefone só muda enquanto
// ninguém conversou — depois que o lead escreve, ele é o endereço do WhatsApp.
func TestEdicaoDeLead_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	conta := s.ContaID.String()
	cat := prepararCatalogoDoCadastro(t, s)
	caminho := "/accounts/" + conta + "/leads"

	_, corpo := s.fazerJSON(http.MethodPost, caminho, map[string]any{"name": "Ana", "phone": "31 98888-7777"})
	ana := lerJSON[leadLido](t, corpo)
	_, corpo = s.fazerJSON(http.MethodPost, caminho, map[string]any{"name": "Bia", "phone": "83 97777-1111"})
	bia := lerJSON[leadLido](t, corpo)

	editar := func(id uuid.UUID, mudanca map[string]any) (int, leadLido, erroLido) {
		t.Helper()
		st, corpo := s.fazerJSON(http.MethodPatch, caminho+"/"+id.String(), mudanca)
		if st == http.StatusOK {
			return st, lerJSON[leadLido](t, corpo), erroLido{}
		}
		return st, leadLido{}, lerJSON[erroLido](t, corpo)
	}

	st, l, e := editar(ana.ID, map[string]any{
		"name": "Ana Souza", "email": "ana@x.com.br", "stage_id": cat.proposta, "assignee_user_id": s.UsuarioID,
		"fields": []map[string]any{{"field_id": cat.imovel, "value": "Apartamento"}},
	})
	if st != http.StatusOK {
		t.Fatalf("editar: %d — %+v", st, e)
	}
	if l.Name != "Ana Souza" || *l.Email != "ana@x.com.br" || *l.StageLabel != "Proposta" || *l.Assignee != s.UsuarioID.String() || l.valor(cat.imovel) != "Apartamento" {
		t.Errorf("depois de editar = %+v", l)
	}
	// Só muda o que veio; vazio limpa.
	st, l, _ = editar(ana.ID, map[string]any{"email": "", "unassign": true,
		"fields": []map[string]any{{"field_id": cat.imovel, "value": ""}}})
	if st != http.StatusOK || l.Name != "Ana Souza" || l.Email != nil || l.Assignee != nil || l.valor(cat.imovel) != "" || *l.StageLabel != "Proposta" {
		t.Errorf("limpar = %d %+v", st, l)
	}

	// Telefone: muda enquanto não há conversa, e não vira o de outro lead.
	if st, _, e := editar(ana.ID, map[string]any{"phone": "83 7777-1111"}); st != http.StatusConflict || e.Code != "lead_ja_existe" || e.Details["id"] != bia.ID.String() {
		t.Errorf("telefone de outro lead = %d %+v", st, e)
	}
	if st, l, _ := editar(ana.ID, map[string]any{"phone": "(31) 98888-6666"}); st != http.StatusOK || l.Phone != "5531988886666" {
		t.Errorf("trocar o telefone antes da conversa = %d %q", st, l.Phone)
	}

	// Ana escreve: sai do "aguardando", e o telefone passa a ser o da conversa.
	leadEscreve(t, s, "553188886666@s.whatsapp.net", "Ana", "oi", false)
	_, corpo = s.fazerJSON(http.MethodGet, caminho+"/"+ana.ID.String(), nil)
	l = lerJSON[leadLido](t, corpo)
	if l.Waiting || !l.HasMessages {
		t.Errorf("depois de escrever: aguardando %v, mensagens %v", l.Waiting, l.HasMessages)
	}
	if st, _, e := editar(ana.ID, map[string]any{"phone": "31 98888-5555"}); st != http.StatusConflict || e.Code != "telefone_em_uso" {
		t.Errorf("trocar o telefone com conversa = %d %+v", st, e)
	}
	// O nome continua editável.
	if st, l, _ := editar(ana.ID, map[string]any{"name": "Ana S."}); st != http.StatusOK || l.Name != "Ana S." {
		t.Errorf("editar nome depois da conversa = %d %q", st, l.Name)
	}
}

// TestContatos_Aceitacao: a mesma pessoa, vista como contato — com os campos
// de contato, não os de lead — e o lead que chegou pelo WhatsApp também está
// na lista.
func TestContatos_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP())
	conta := s.ContaID.String()
	cat := prepararCatalogoDoCadastro(t, s)
	caminho := "/accounts/" + conta + "/contacts"

	st, corpo := s.fazerJSON(http.MethodPost, caminho, map[string]any{
		"name": "Carla", "phone": "+55 11 98888-1234", "email": "carla@loja.com",
		"fields": []map[string]any{{"field_id": cat.cpf, "value": "123.456.789-00"}},
	})
	if st != http.StatusCreated {
		t.Fatalf("cadastrar contato: %d — %s", st, corpo)
	}
	carla := lerJSON[leadLido](t, corpo)
	if carla.Phone != "5511988881234" || carla.Origin != "manual" || carla.valor(cat.cpf) != "123.456.789-00" || *carla.StageLabel != "Novo" {
		t.Errorf("contato = %+v", carla)
	}
	for _, f := range carla.Fields {
		if f.FieldID == cat.imovel.String() {
			t.Error("a ficha do contato trouxe campo de lead")
		}
	}
	// Campo de lead não entra pelo contato.
	if st, _ := s.fazerJSON(http.MethodPost, caminho, map[string]any{"phone": "11 97777-0000",
		"fields": []map[string]any{{"field_id": cat.imovel, "value": "Casa"}}}); st != http.StatusNotFound {
		t.Errorf("campo de lead pelo contato = %d, queria 404", st)
	}

	// Lead que chegou pelo WhatsApp está na lista, com a origem dele.
	whats := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, chat_id) VALUES ($1,$2,'Dora','5521977776666','5521977776666@s.whatsapp.net')`, whats, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id) VALUES ($1,$2,'in','lead','text','oi',$3)`, s.ContaID, whats, "wamid-cad-"+whats.String()[:8])
	st, corpo = s.fazerJSON(http.MethodGet, caminho+"?q=dora", nil)
	lista := lerJSON[struct {
		Items []leadLido `json:"items"`
	}](t, corpo)
	if st != http.StatusOK || len(lista.Items) != 1 || lista.Items[0].Origin != "whatsapp" || !lista.Items[0].HasMessages || lista.Items[0].Waiting {
		t.Errorf("contato do WhatsApp = %d %+v", st, lista.Items)
	}

	// Editar o contato: e-mail vazio apaga, o campo muda.
	st, corpo = s.fazerJSON(http.MethodPatch, caminho+"/"+carla.ID.String(), map[string]any{
		"email": "", "fields": []map[string]any{{"field_id": cat.cpf, "value": "987.654.321-00"}},
	})
	c := lerJSON[leadLido](t, corpo)
	if st != http.StatusOK || c.Email != nil || c.valor(cat.cpf) != "987.654.321-00" || c.Name != "Carla" {
		t.Errorf("editar contato = %d %+v", st, c)
	}
	if st, _ := s.fazerJSON(http.MethodGet, caminho+"?q=carla@loja", nil); st != http.StatusOK {
		t.Errorf("busca por e-mail: %d", st)
	}
	// O titular anonimizado some da lista.
	mustExec(t, s.DB, `UPDATE conversations SET phone='', name='[titular removido]' WHERE id=$1`, whats)
	_, corpo = s.fazerJSON(http.MethodGet, caminho, nil)
	if strings.Contains(string(corpo), whats.String()) {
		t.Error("titular anonimizado continua na lista de contatos")
	}
}

// TestCadastroNoKommo_Aceitacao: cadastrar não fala com o Kommo; quando o lead
// escreve, UM card nasce na etapa do cadastro — campo de lead no card, campo de
// contato e e-mail no contato. Depois, editar campo de contato vai ao contato
// do card, e campo de lead ao card.
func TestCadastroNoKommo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp(), comKommo(cenarioKommo{}))
	ctx := context.Background()
	conta := s.ContaID.String()
	catalogoKommoDeTeste(t, s)
	cpf := uuid.New()
	mustExec(t, s.DB, `INSERT INTO custom_fields (id, account_id, entity, name, field_type, external_id) VALUES ($1,$2,'contact','CPF','text',601)`, cpf, s.ContaID)
	var visita, bairro uuid.UUID
	_ = s.DB.QueryRow(ctx, `SELECT id FROM pipeline_stages WHERE account_id=$1 AND name='Visita'`, s.ContaID).Scan(&visita)
	_ = s.DB.QueryRow(ctx, `SELECT id FROM custom_fields WHERE account_id=$1 AND name='Bairro'`, s.ContaID).Scan(&bairro)

	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+conta+"/leads", map[string]any{
		"name": "Carla", "phone": "11 98888-1234", "email": "carla@loja.com", "stage_id": visita,
		"fields": []map[string]any{{"field_id": bairro, "value": "Centro"}},
	})
	if st != http.StatusCreated {
		t.Fatalf("cadastrar: %d — %s", st, corpo)
	}
	carla := lerJSON[leadLido](t, corpo)
	// Antes de escrever, tudo fica só no painel — até a mudança de etapa. O
	// número tem card antigo no Kommo? Não importa: ninguém escreve nele antes
	// de a pessoa aparecer.
	if st, corpo := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/contacts/"+carla.ID.String(), map[string]any{
		"fields": []map[string]any{{"field_id": cpf, "value": "123.456.789-00"}},
	}); st != http.StatusOK {
		t.Fatalf("campo de contato: %d — %s", st, corpo)
	}
	var proposta uuid.UUID
	_ = s.DB.QueryRow(ctx, `SELECT id FROM pipeline_stages WHERE account_id=$1 AND name='Proposta'`, s.ContaID).Scan(&proposta)
	if st, corpo := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/leads/"+carla.ID.String(), map[string]any{"stage_id": proposta}); st != http.StatusOK {
		t.Fatalf("mover antes de escrever: %d — %s", st, corpo)
	}
	if st, corpo := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/leads/"+carla.ID.String(), map[string]any{"stage_id": visita}); st != http.StatusOK {
		t.Fatalf("mover de volta: %d — %s", st, corpo)
	}
	if n := s.Kommo.Total(); n != 0 {
		t.Fatalf("cadastrar falou com o Kommo antes do lead escrever: %d chamadas", n)
	}
	var cardStatus string
	_ = s.DB.QueryRow(ctx, `SELECT card_status FROM imported_leads WHERE conversation_id=$1`, carla.ID).Scan(&cardStatus)
	if cardStatus != "pending" {
		t.Errorf("card_status = %s, queria pending", cardStatus)
	}

	leadEscreve(t, s, "5511988881234@s.whatsapp.net", "Carla", "oi", false)
	pedido := string(s.Kommo.UmaEm(t, "/api/v4/leads/complex").Corpo)
	var card []struct {
		PipelineID int64            `json:"pipeline_id"`
		StatusID   int64            `json:"status_id"`
		Campos     []map[string]any `json:"custom_fields_values"`
		Embedded   struct {
			Contatos []struct {
				Campos []map[string]any `json:"custom_fields_values"`
			} `json:"contacts"`
		} `json:"_embedded"`
	}
	if err := json.Unmarshal([]byte(pedido), &card); err != nil || len(card) != 1 {
		t.Fatalf("pedido ilegível: %v — %s", err, pedido)
	}
	noCard, _ := json.Marshal(card[0].Campos)
	noContato, _ := json.Marshal(card[0].Embedded.Contatos)
	if card[0].PipelineID != 9000 || card[0].StatusID != 142002 {
		t.Errorf("card nasceu em %d/%d, queria 9000/142002 (Visita)", card[0].PipelineID, card[0].StatusID)
	}
	if !strings.Contains(string(noCard), `"field_id":502`) || strings.Contains(string(noCard), `601`) {
		t.Errorf("campos do card = %s", noCard)
	}
	for _, trecho := range []string{`"field_id":601`, `123.456.789-00`, `"field_code":"EMAIL"`, `carla@loja.com`} {
		if !strings.Contains(string(noContato), trecho) {
			t.Errorf("contato do card sem %s: %s", trecho, noContato)
		}
	}

	// Editar depois do card: contato no contato, lead no card.
	if st, corpo := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/contacts/"+carla.ID.String(), map[string]any{
		"fields": []map[string]any{{"field_id": cpf, "value": "987.654.321-00"}},
	}); st != http.StatusOK {
		t.Fatalf("editar contato com card: %d — %s", st, corpo)
	}
	var patches []string
	for _, r := range s.Kommo.Em("/api/v4/contacts/880001") {
		if r.Metodo == http.MethodPatch {
			patches = append(patches, string(r.Corpo))
		}
	}
	if len(patches) != 1 || !strings.Contains(patches[0], `"field_id":601`) || !strings.Contains(patches[0], "987.654.321-00") {
		t.Errorf("escritas no contato do card = %v; queria uma, com o CPF novo", patches)
	}
	if st, corpo := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/leads/"+carla.ID.String(), map[string]any{
		"fields": []map[string]any{{"field_id": bairro, "value": "Savassi"}},
	}); st != http.StatusOK {
		t.Fatalf("editar lead com card: %d — %s", st, corpo)
	}
	achou := false
	for _, r := range s.Kommo.Em("/api/v4/leads/7700001") {
		if r.Metodo == http.MethodPatch && strings.Contains(string(r.Corpo), `"field_id":502`) && strings.Contains(string(r.Corpo), "Savassi") {
			achou = true
		}
	}
	if !achou {
		t.Error("campo de lead editado não foi ao card")
	}
}
