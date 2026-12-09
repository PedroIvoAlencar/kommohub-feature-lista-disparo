package kommo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/account"
)

func TestLeadPorID(t *testing.T) {
	// A resposta traz dois contatos; o principal (is_main) é o que importa.
	corpo := `{
		"id": 8230490,
		"name": "Autolead: Lead #6621392",
		"created_at": 2000,
		"updated_at": 3000,
		"_embedded": {
			"contacts": [
				{"id": 40, "is_main": false},
				{"id": 55, "is_main": true}
			]
		}
	}`

	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/8230490": json200(corpo),
	}))

	lead, err := cliente.LeadPorID(context.Background(), 8230490)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if lead.ExternoID != 8230490 {
		t.Errorf("ExternoID=%d, queria 8230490", lead.ExternoID)
	}
	if lead.ContatoID != 55 {
		t.Errorf("ContatoID=%d, queria o principal 55", lead.ContatoID)
	}
	if !lead.Criado.Equal(time.Unix(2000, 0).UTC()) {
		t.Errorf("Criado=%v, queria 2000 epoch", lead.Criado)
	}
	if q := grav.em(t, 0).Query.Get("with"); q != "contacts" {
		t.Errorf("query with=%q, queria contacts", q)
	}
}

func TestLeadsDoContato(t *testing.T) {
	// O contato traz seus cards embutidos (`with=leads`) — só os ids — e a data
	// de criação vem numa segunda leitura em lote (`/leads?filter[id]`): sem
	// ela, MaisAntigo caía sempre no menor id, e lead importado (id novo,
	// negócio antigo) perdia a escolha para a cópia.
	corpo := `{
		"id": 55,
		"name": "Fulano",
		"_embedded": {
			"leads": [
				{"id": 6621392},
				{"id": 8230490}
			]
		}
	}`
	lote := `{"_embedded": {"leads": [
		{"id": 6621392, "created_at": 1000},
		{"id": 8230490, "created_at": 2000}
	]}}`

	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/contacts/55": json200(corpo),
		"/api/v4/leads":       json200(lote),
	}))

	leads, err := cliente.LeadsDoContato(context.Background(), 55)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(leads) != 2 || leads[0].ExternoID != 6621392 || leads[1].ExternoID != 8230490 {
		t.Fatalf("cards = %+v, queria [6621392 8230490]", leads)
	}
	if leads[0].Criado.Unix() != 1000 || leads[1].Criado.Unix() != 2000 {
		t.Errorf("datas = %v e %v, queriam 1000 e 2000 (hidratação do created_at)", leads[0].Criado.Unix(), leads[1].Criado.Unix())
	}

	if got := grav.em(t, 0).Query.Get("with"); got != "leads" {
		t.Errorf("query with = %q, queria leads (embed dos cards no contato)", got)
	}
	if got := grav.em(t, 1).Query.Get("filter[id][0]"); got != "6621392" {
		t.Errorf("filtro do lote = %q, queria 6621392 (hidratação em lote por id)", got)
	}
}

func TestLeadsDoContatoSemDataQuandoOLoteFalha(t *testing.T) {
	// A hidratação é melhor-esforço: o lote falhando, os ids sobrevivem com a
	// data zerada (o desempate por menor id decide, como antes) — um soluço de
	// leitura não pode sumir com cards conhecidos.
	corpo := `{"id": 55, "_embedded": {"leads": [{"id": 6621392}]}}`
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/contacts/55": json200(corpo),
		"/api/v4/leads": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		},
	}))

	leads, err := cliente.LeadsDoContato(context.Background(), 55)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if len(leads) != 1 || leads[0].ExternoID != 6621392 || !leads[0].Criado.IsZero() {
		t.Fatalf("cards = %+v, queria só 6621392 com data zerada", leads)
	}
}

func TestCriarLead(t *testing.T) {
	// O /leads/complex cria card+contato numa chamada e devolve o id do card.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/complex": json200(`[{"id": 9911223, "contact_id": 777}]`),
	}))

	id, err := cliente.CriarLead(context.Background(), "Maria", "5511988887777")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if id != 9911223 {
		t.Errorf("id = %d, queria 9911223", id)
	}
	corpo := string(grav.em(t, 0).Corpo)
	for _, trecho := range []string{`"name":"Maria"`, `"field_code":"PHONE"`, `"value":"5511988887777"`} {
		if !strings.Contains(corpo, trecho) {
			t.Errorf("corpo não contém %s\n  corpo: %s", trecho, corpo)
		}
	}
}

func TestCriarLeadCom(t *testing.T) {
	// Funil, etapa e campos no MESMO /leads/complex: o card nasce no lugar.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/complex": json200(`[{"id": 9911224, "contact_id": 778}]`),
	}))

	id, err := cliente.CriarLeadCom(context.Background(), account.NovoLead{
		Nome: "Paula", Telefone: "5531988887777", FunilExternoID: 9000, EtapaExternaID: 142001,
		Campos: map[int64]any{502: []string{"Casa", "Sítio"}, 501: "Centro"},
	})
	if err != nil || id != 9911224 {
		t.Fatalf("id = %d, err = %v", id, err)
	}
	corpo := string(grav.em(t, 0).Corpo)
	for _, trecho := range []string{
		`"pipeline_id":9000`, `"status_id":142001`,
		`{"field_id":501,"values":[{"value":"Centro"}]}`,
		`{"field_id":502,"values":[{"value":"Casa"},{"value":"Sítio"}]}`,
		`"value":"5531988887777"`,
	} {
		if !strings.Contains(corpo, trecho) {
			t.Errorf("corpo não contém %s\n  corpo: %s", trecho, corpo)
		}
	}
}

func TestCriarLeadComApelidoDaPlataformaSemTelefone(t *testing.T) {
	// O comprador do Mercado Livre não tem telefone nem @: o apelido na
	// plataforma é o que identifica o card — e o nome dele, quando falta nome.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/complex": json200(`[{"id": 1}]`),
	}))
	if _, err := cliente.CriarLeadCom(context.Background(), account.NovoLead{Apelido: "joao.compras88 no Mercado Livre"}); err != nil {
		t.Fatal(err)
	}
	if corpo := string(grav.em(t, 0).Corpo); !strings.Contains(corpo, `"name":"joao.compras88 no Mercado Livre"`) || strings.Contains(corpo, "PHONE") {
		t.Errorf("corpo = %s", corpo)
	}
	if _, err := cliente.CriarLeadCom(context.Background(), account.NovoLead{Nome: "Sem Contato"}); err == nil {
		t.Error("card sem telefone, @ nem apelido foi aceito")
	}
}

func TestCriarLeadComEtapaSemFunilDeixaOKommoEscolher(t *testing.T) {
	// status_id sem pipeline_id é ambíguo (142/143 repetem em todo funil):
	// melhor não mandar nenhum dos dois do que cair no funil errado.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/complex": json200(`[{"id": 1}]`),
	}))
	if _, err := cliente.CriarLeadCom(context.Background(), account.NovoLead{Telefone: "5531988887777", EtapaExternaID: 142}); err != nil {
		t.Fatal(err)
	}
	if corpo := string(grav.em(t, 0).Corpo); strings.Contains(corpo, "status_id") || strings.Contains(corpo, "pipeline_id") {
		t.Errorf("mandou etapa sem funil: %s", corpo)
	}
}

func TestRecusaDoKommoEhErrDadosRecusados(t *testing.T) {
	// 400 é certeza de que nada foi gravado — quem chama decide tentar por
	// outro caminho. Timeout/5xx NÃO podem cair aqui.
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/complex": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"title":"Bad Request","validation-errors":[]}`))
		},
	}))
	_, err := cliente.CriarLeadCom(context.Background(), account.NovoLead{Telefone: "5531988887777"})
	if !errors.Is(err, account.ErrDadosRecusados) {
		t.Fatalf("err = %v, queria ErrDadosRecusados", err)
	}
	if !strings.Contains(err.Error(), "o Kommo recusou POST /leads/complex (HTTP 400)") {
		t.Errorf("mensagem mudou: %q", err.Error())
	}
}

func TestCriarLeadComLevaEmailECamposDoContatoNoContato(t *testing.T) {
	// Campo de contato no card é recusado pelo Kommo: ele vai no contato
	// embutido, junto do e-mail no campo padrão EMAIL.
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/complex": json200(`[{"id": 1}]`),
	}))
	_, err := cliente.CriarLeadCom(context.Background(), account.NovoLead{
		Nome: "Carla", Telefone: "5511988881234", Email: "carla@loja.com",
		Campos: map[int64]any{501: "Casa"}, CamposDoContato: map[int64]any{601: "123.456.789-00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var pedido []struct {
		Campos   []map[string]any `json:"custom_fields_values"`
		Embedded struct {
			Contatos []struct {
				Campos []map[string]any `json:"custom_fields_values"`
			} `json:"contacts"`
		} `json:"_embedded"`
	}
	if err := json.Unmarshal(grav.em(t, 0).Corpo, &pedido); err != nil || len(pedido) != 1 || len(pedido[0].Embedded.Contatos) != 1 {
		t.Fatalf("corpo ilegível: %v — %s", err, grav.em(t, 0).Corpo)
	}
	noCard, _ := json.Marshal(pedido[0].Campos)
	noContato, _ := json.Marshal(pedido[0].Embedded.Contatos[0].Campos)
	if !strings.Contains(string(noCard), `"field_id":501`) || strings.Contains(string(noCard), `601`) {
		t.Errorf("campos no card = %s; queria só o de lead", noCard)
	}
	for _, trecho := range []string{`"field_code":"PHONE"`, `"field_code":"EMAIL"`, `"value":"carla@loja.com"`, `"field_id":601`} {
		if !strings.Contains(string(noContato), trecho) {
			t.Errorf("contato sem %s: %s", trecho, noContato)
		}
	}
}

func TestPreencherCampoDoContato(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/contacts/55": json200(`{}`),
	}))
	if err := cliente.PreencherCampoDoContato(context.Background(), 55, 601, "987"); err != nil {
		t.Fatal(err)
	}
	r := grav.em(t, 0)
	if r.Metodo != http.MethodPatch || !strings.Contains(string(r.Corpo), `{"field_id":601,"values":[{"value":"987"}]}`) {
		t.Errorf("pedido = %s %s", r.Metodo, r.Corpo)
	}
}
