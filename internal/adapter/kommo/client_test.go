package kommo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"

	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/platform/ratelimit"
)

const contaDeTeste = "conta-de-teste"

// chaveDoBalde é a chave que o Limiter monta a partir do que passamos em New:
// "rl:" do ratelimit + "kommo:" do adapter + o id da conta.
const chaveDoBalde = "rl:kommo:" + contaDeTeste

// ---------------------------------------------------------------- andaimes

type registro struct {
	Metodo  string
	Caminho string
	Query   url.Values
	Corpo   []byte
	Auth    string
}

type gravador struct {
	mu    sync.Mutex
	itens []registro
}

func (g *gravador) envolver(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)

		g.mu.Lock()
		g.itens = append(g.itens, registro{
			Metodo:  r.Method,
			Caminho: r.URL.Path,
			Query:   r.URL.Query(),
			Corpo:   corpo,
			Auth:    r.Header.Get("Authorization"),
		})
		g.mu.Unlock()

		r.Body = io.NopCloser(bytes.NewReader(corpo))
		h(w, r)
	}
}

func (g *gravador) total() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.itens)
}

func (g *gravador) em(t *testing.T, i int) registro {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if i >= len(g.itens) {
		t.Fatalf("esperava ao menos %d requisições, houve %d", i+1, len(g.itens))
	}
	return g.itens[i]
}

// novoAmbiente monta um Kommo de mentira e um limitador sobre um Redis de teste.
func novoAmbiente(t *testing.T, h http.HandlerFunc) (*Client, *gravador, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	grav := &gravador{}
	srv := httptest.NewServer(grav.envolver(h))
	t.Cleanup(srv.Close)

	c := New("teste", "token-de-teste", ratelimit.New(rdb), contaDeTeste, nil)
	c.base = srv.URL + "/api/v4"
	// O teste não pode gastar segundos reais esperando backoff.
	c.esperaBase = time.Millisecond

	return c, grav, mr
}

// roteador despacha por caminho para deixar cada teste declarar só o que usa.
func roteador(t *testing.T, rotas map[string]http.HandlerFunc) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if h, ok := rotas[r.URL.Path]; ok {
			h(w, r)
			return
		}
		t.Errorf("o cliente chamou uma rota não prevista pelo teste: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotImplemented)
	}
}

func json200(corpo string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, corpo)
	}
}

func decodificar(t *testing.T, bruto []byte, destino any) {
	t.Helper()
	if err := json.Unmarshal(bruto, destino); err != nil {
		t.Fatalf("corpo enviado ao Kommo não é JSON válido (%s): %v", bruto, err)
	}
}

// ---------------------------------------------------------------- status → erro nomeado

func TestStatusViraErroNomeado(t *testing.T) {
	casos := []struct {
		nota     string
		status   int
		esperado error
	}{
		{"401 é token recusado", http.StatusUnauthorized, account.ErrTokenRecusado},
		{"404 é registro sumido", http.StatusNotFound, account.ErrNaoEncontrado},
		{"429 é limite excedido", http.StatusTooManyRequests, account.ErrLimiteExcedido},
		{"500 é indisponibilidade", http.StatusInternalServerError, account.ErrIndisponivel},
		{"503 é indisponibilidade", http.StatusServiceUnavailable, account.ErrIndisponivel},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			cliente, _, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
			})

			_, err := cliente.ListarFunis(context.Background())
			if !errors.Is(err, c.esperado) {
				t.Fatalf("HTTP %d devolveu %v, esperava algo que casasse com %v", c.status, err, c.esperado)
			}
		})
	}
}

func TestTimeoutViraIndisponivel(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})
	cliente.http.Timeout = 40 * time.Millisecond

	_, err := cliente.ListarFunis(context.Background())
	if !errors.Is(err, account.ErrIndisponivel) {
		t.Fatalf("timeout devolveu %v, esperava algo que casasse com ErrIndisponivel", err)
	}
}

// Um 4xx de validação não é nenhum dos erros nomeados: quem chamou mandou dado
// ruim e precisa ler a mensagem, não retentar.
func TestValidacaoNaoViraErroNomeado(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"detail":"nome já existe"}`)
	})

	err := cliente.RenomearFunil(context.Background(), 7, "Vendas")
	if err == nil {
		t.Fatal("esperava erro no HTTP 422")
	}
	for _, nomeado := range []error{
		account.ErrTokenRecusado, account.ErrIndisponivel,
		account.ErrLimiteExcedido, account.ErrNaoEncontrado,
	} {
		if errors.Is(err, nomeado) {
			t.Fatalf("422 casou com %v; deveria ser um erro de validação comum", nomeado)
		}
	}
	if grav.total() != 1 {
		t.Errorf("422 gerou %d requisições; validação não deve ser retentada", grav.total())
	}
}

func TestTokenVaiNoCabecalho(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, json200(`{"_embedded":{"pipelines":[]}}`))

	if _, err := cliente.ListarFunis(context.Background()); err != nil {
		t.Fatalf("listagem falhou: %v", err)
	}
	if got := grav.em(t, 0).Auth; got != "Bearer token-de-teste" {
		t.Errorf("Authorization = %q, esperava %q", got, "Bearer token-de-teste")
	}
}

// ---------------------------------------------------------------- retentativas

func TestRetentaEmFalhaRecuperavel(t *testing.T) {
	casos := []struct {
		nota   string
		status int
	}{
		{"429 é retentado", http.StatusTooManyRequests},
		{"500 é retentado", http.StatusInternalServerError},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			var mu sync.Mutex
			chamadas := 0

			cliente, grav, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
				mu.Lock()
				chamadas++
				n := chamadas
				mu.Unlock()

				if n < 3 {
					w.WriteHeader(c.status)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"_embedded":{"pipelines":[{"id":1,"name":"Vendas","sort":1}]}}`)
			})

			funis, err := cliente.ListarFunis(context.Background())
			if err != nil {
				t.Fatalf("esperava sucesso na terceira tentativa, veio %v", err)
			}
			if len(funis) != 1 {
				t.Fatalf("esperava 1 funil, vieram %d", len(funis))
			}
			if grav.total() != 3 {
				t.Errorf("houve %d requisições, esperava 3 (duas falhas e o acerto)", grav.total())
			}
		})
	}
}

func TestNaoRetentaEmTokenRecusado(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	_, err := cliente.ListarFunis(context.Background())
	if !errors.Is(err, account.ErrTokenRecusado) {
		t.Fatalf("erro foi %v, esperava ErrTokenRecusado", err)
	}
	if grav.total() != 1 {
		t.Errorf("401 gerou %d requisições; retentar token recusado só queima o limite", grav.total())
	}
}

func TestDesisteDepoisDoLimiteDeTentativas(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})

	_, err := cliente.ListarFunis(context.Background())
	if !errors.Is(err, account.ErrIndisponivel) {
		t.Fatalf("erro foi %v, esperava ErrIndisponivel preservado no wrapping", err)
	}
	if grav.total() != tentativasMax {
		t.Errorf("houve %d requisições, esperava %d", grav.total(), tentativasMax)
	}
}

func TestRetryAfterEhRespeitado(t *testing.T) {
	var mu sync.Mutex
	primeira := true

	cliente, _, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		agoraEhAPrimeira := primeira
		primeira = false
		mu.Unlock()

		if agoraEhAPrimeira {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"_embedded":{"pipelines":[]}}`)
	})

	inicio := time.Now()
	if _, err := cliente.ListarFunis(context.Background()); err != nil {
		t.Fatalf("esperava sucesso na segunda tentativa, veio %v", err)
	}

	// O backoff próprio começa em 1ms neste teste; só o Retry-After explica uma
	// espera perto de um segundo.
	if passou := time.Since(inicio); passou < 900*time.Millisecond {
		t.Errorf("esperou %s antes de retentar; o Retry-After de 1s foi ignorado", passou)
	}
}

func TestContextoCanceladoNaoRetenta(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	ctx, cancelar := context.WithCancel(context.Background())
	cancelar()

	if _, err := cliente.ListarFunis(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("erro foi %v, esperava context.Canceled", err)
	}
	if grav.total() != 0 {
		t.Errorf("houve %d requisições com o contexto já cancelado, esperava 0", grav.total())
	}
}

// ---------------------------------------------------------------- lacuna 13: tipo de campo

func TestTipoDeCampoIdaEVolta(t *testing.T) {
	casos := []struct {
		dominio account.TipoCampo
		kommo   string
	}{
		{account.CampoTexto, "text"},
		{account.CampoNumero, "numeric"},
		{account.CampoSelecao, "select"},
		{account.CampoMultiSelecao, "multiselect"},
		{account.CampoData, "date"},
		{account.CampoDataHora, "date_time"},
	}

	for _, c := range casos {
		t.Run(string(c.dominio), func(t *testing.T) {
			kommo, err := tipoParaKommo(c.dominio)
			if err != nil {
				t.Fatalf("tipoParaKommo(%q) falhou: %v", c.dominio, err)
			}
			if kommo != c.kommo {
				t.Fatalf("tipoParaKommo(%q) = %q, esperava %q", c.dominio, kommo, c.kommo)
			}

			volta, ok := tipoDoKommo(kommo)
			if !ok {
				t.Fatalf("tipoDoKommo(%q) não reconheceu o tipo que acabamos de gerar", kommo)
			}
			if volta != c.dominio {
				t.Fatalf("ida e volta de %q virou %q", c.dominio, volta)
			}
		})
	}
}

// O par que a v1 erra: "Data e hora" no rótulo, date_time na API.
func TestDataHoraNaoEhData(t *testing.T) {
	if kommo, _ := tipoParaKommo(account.CampoDataHora); kommo != "date_time" {
		t.Errorf("datetime virou %q no Kommo, esperava date_time", kommo)
	}
	if kommo, _ := tipoParaKommo(account.CampoData); kommo != "date" {
		t.Errorf("date virou %q no Kommo, esperava date", kommo)
	}

	if t2, _ := tipoDoKommo("date_time"); t2 != account.CampoDataHora {
		t.Errorf("date_time virou %q, esperava datetime", t2)
	}
	if t2, _ := tipoDoKommo("date"); t2 != account.CampoData {
		t.Errorf("date virou %q, esperava date", t2)
	}

	// A consequência prática de errar o par: o gatilho agendado deixa de achar
	// os campos de data e hora.
	for _, tipo := range []account.TipoCampo{account.CampoData, account.CampoDataHora} {
		if !tipo.EhData() {
			t.Errorf("%q deveria servir de âncora para gatilho agendado", tipo)
		}
	}
}

func TestTipoDesconhecidoNaoInventaEquivalente(t *testing.T) {
	if _, err := tipoParaKommo(account.TipoCampo("arquivo")); err == nil {
		t.Error("tipo inexistente deveria virar erro em vez de campo torto no CRM")
	}
	if _, ok := tipoDoKommo("smart_address"); ok {
		t.Error("smart_address não tem equivalente e não pode ser mapeado")
	}
}

func TestTipoAproximadoSoValeNaLeitura(t *testing.T) {
	tipo, ok := tipoDoKommo("textarea")
	if !ok || tipo != account.CampoTexto {
		t.Fatalf("textarea virou (%q, %v), esperava (text, true)", tipo, ok)
	}
	// E o caminho inverso nunca produz textarea.
	if kommo, _ := tipoParaKommo(account.CampoTexto); kommo != "text" {
		t.Errorf("text virou %q no Kommo, esperava text", kommo)
	}
}

func TestCampoComTipoSemEquivalenteEhIgnorado(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/custom_fields": json200(`{
			"_embedded":{"custom_fields":[
				{"id":1,"name":"Origem","type":"select","is_required":true},
				{"id":2,"name":"Contrato","type":"file"},
				{"id":3,"name":"Retorno","type":"date_time"}
			]}
		}`),
	}))

	campos, err := cliente.ListarCampos(context.Background(), account.EntidadeLead)
	if err != nil {
		t.Fatalf("listagem falhou: %v", err)
	}
	if len(campos) != 2 {
		t.Fatalf("vieram %d campos, esperava 2 (o de tipo file é ignorado)", len(campos))
	}
	if campos[0].Tipo != account.CampoSelecao || !campos[0].Obrigatorio {
		t.Errorf("primeiro campo veio %+v, esperava select obrigatório", campos[0])
	}
	if campos[1].Tipo != account.CampoDataHora {
		t.Errorf("segundo campo veio %q, esperava datetime", campos[1].Tipo)
	}
	if campos[1].ExternoID == nil || *campos[1].ExternoID != 3 {
		t.Errorf("id externo do segundo campo veio %v, esperava 3", campos[1].ExternoID)
	}
}

func TestCriarCampoTraduzOTipo(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/contacts/custom_fields": json200(`{"_embedded":{"custom_fields":[{"id":99}]}}`),
	}))

	id, err := cliente.CriarCampo(context.Background(), account.EntidadeContato, "Retorno", account.CampoDataHora)
	if err != nil {
		t.Fatalf("criação falhou: %v", err)
	}
	if id != 99 {
		t.Errorf("id devolvido foi %d, esperava 99", id)
	}

	var enviado []map[string]any
	decodificar(t, grav.em(t, 0).Corpo, &enviado)
	if len(enviado) != 1 || enviado[0]["type"] != "date_time" {
		t.Errorf("corpo enviado foi %v, esperava type date_time", enviado)
	}
}

// ---------------------------------------------------------------- paginação HAL

func TestPaginacaoSegueLinksNext(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/custom_fields": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")

			if r.URL.Query().Get("page") == "1" {
				_, _ = io.WriteString(w, `{
					"_page":1,
					"_links":{"self":{"href":"x"},"next":{"href":"x?page=2"}},
					"_embedded":{"custom_fields":[{"id":1,"name":"A","type":"text"}]}
				}`)
				return
			}
			// Sem _links.next: acabou.
			_, _ = io.WriteString(w, `{
				"_page":2,
				"_links":{"self":{"href":"x"}},
				"_embedded":{"custom_fields":[{"id":2,"name":"B","type":"numeric"}]}
			}`)
		},
	}))

	campos, err := cliente.ListarCampos(context.Background(), account.EntidadeLead)
	if err != nil {
		t.Fatalf("listagem falhou: %v", err)
	}
	if len(campos) != 2 {
		t.Fatalf("vieram %d campos, esperava 2 (uma página cada)", len(campos))
	}
	if grav.total() != 2 {
		t.Fatalf("houve %d requisições, esperava 2", grav.total())
	}
	if got := grav.em(t, 0).Query.Get("limit"); got != "250" {
		t.Errorf("limite pedido foi %q, esperava 250 (máximo do Kommo)", got)
	}
	if got := grav.em(t, 1).Query.Get("page"); got != "2" {
		t.Errorf("segunda requisição pediu a página %q, esperava 2", got)
	}
}

func TestPaginaSemNextNaoPedeOutra(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/tags": json200(`{
			"_page":1,
			"_links":{"self":{"href":"x"}},
			"_embedded":{"tags":[{"id":5,"name":"quente"}]}
		}`),
	}))

	tags, err := cliente.ListarTags(context.Background(), account.EntidadeLead)
	if err != nil {
		t.Fatalf("listagem falhou: %v", err)
	}
	if len(tags) != 1 || tags[0].Nome != "quente" {
		t.Fatalf("tags vieram %+v, esperava uma tag 'quente'", tags)
	}
	if grav.total() != 1 {
		t.Errorf("houve %d requisições, esperava 1", grav.total())
	}
}

func TestRespostaVaziaEhListaVaziaNaoErro(t *testing.T) {
	casos := []struct {
		nota   string
		status int
		corpo  string
	}{
		{"204 sem corpo", http.StatusNoContent, ""},
		{"200 com corpo em branco", http.StatusOK, ""},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
				"/api/v4/contacts/tags": func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(c.status)
					_, _ = io.WriteString(w, c.corpo)
				},
			}))

			tags, err := cliente.ListarTags(context.Background(), account.EntidadeContato)
			if err != nil {
				t.Fatalf("coleção vazia virou erro: %v", err)
			}
			if len(tags) != 0 {
				t.Fatalf("vieram %d tags de uma resposta vazia", len(tags))
			}
		})
	}
}

func TestBuscaCom204DevolvePaginaVazia(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/pipelines": json200(`{"_embedded":{"pipelines":[]}}`),
		"/api/v4/leads": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		},
	}))

	pagina, err := cliente.BuscarLeads(context.Background(), "ninguém", 3)
	if err != nil {
		t.Fatalf("busca sem resultado virou erro: %v", err)
	}
	if len(pagina.Itens) != 0 || pagina.TemMais {
		t.Fatalf("página veio %+v, esperava vazia e sem continuação", pagina)
	}
	if pagina.Pagina != 3 {
		t.Errorf("página informada foi %d, esperava 3", pagina.Pagina)
	}
}

// ---------------------------------------------------------------- busca

func TestBuscarLeadsTraduzIdsEmNomes(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/pipelines": json200(`{
			"_embedded":{"pipelines":[
				{"id":10,"name":"Vendas","sort":1,"_embedded":{"statuses":[
					{"id":100,"name":"Negociação","sort":20,"color":"#fff","pipeline_id":10}
				]}}
			]}
		}`),
		"/api/v4/leads": json200(`{
			"_page":1,
			"_links":{"self":{"href":"x"},"next":{"href":"x?page=2"}},
			"_embedded":{"leads":[
				{"id":7,"name":"Padaria do Zé","price":1500,"status_id":100,"pipeline_id":10,
				 "updated_at":1754481600,"_embedded":{"tags":[{"id":3,"name":"quente"}]}}
			]}
		}`),
	}))

	pagina, err := cliente.BuscarLeads(context.Background(), "padaria", 1)
	if err != nil {
		t.Fatalf("busca falhou: %v", err)
	}
	if len(pagina.Itens) != 1 {
		t.Fatalf("vieram %d leads, esperava 1", len(pagina.Itens))
	}

	lead := pagina.Itens[0]
	if lead.Funil != "Vendas" || lead.Etapa != "Negociação" {
		t.Errorf("funil/etapa vieram %q/%q, esperava Vendas/Negociação", lead.Funil, lead.Etapa)
	}
	if lead.Valor != 150000 {
		t.Errorf("valor veio %d, esperava 150000 centavos para um preço de 1500", lead.Valor)
	}
	if !lead.Atualizado.Equal(time.Unix(1754481600, 0).UTC()) {
		t.Errorf("updated_at virou %s; o Kommo manda segundos epoch", lead.Atualizado)
	}
	if len(lead.Tags) != 1 || lead.Tags[0] != "quente" {
		t.Errorf("tags vieram %v, esperava [quente]", lead.Tags)
	}
	if !pagina.TemMais {
		t.Error("_links.next presente deveria virar TemMais")
	}

	// O filtro é do servidor, não do navegador (lacuna 17).
	var buscaLeads registro
	for i := 0; i < grav.total(); i++ {
		if r := grav.em(t, i); r.Caminho == "/api/v4/leads" {
			buscaLeads = r
		}
	}
	if got := buscaLeads.Query.Get("query"); got != "padaria" {
		t.Errorf("termo enviado ao Kommo foi %q, esperava padaria", got)
	}
	if got := buscaLeads.Query.Get("limit"); got != "50" {
		t.Errorf("limite da busca foi %q, esperava 50", got)
	}
}

func TestBuscarContatosExtraiTelefoneEEmail(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/contacts": json200(`{
			"_page":1,
			"_links":{"self":{"href":"x"}},
			"_embedded":{"contacts":[
				{"id":42,"name":"Zé","updated_at":1754481600,"custom_fields_values":[
					{"field_code":"PHONE","values":[{"value":"5511999990000"}]},
					{"field_code":"EMAIL","values":[{"value":"ze@padaria.com"}]}
				]}
			]}
		}`),
	}))

	pagina, err := cliente.BuscarContatos(context.Background(), "zé", 1)
	if err != nil {
		t.Fatalf("busca falhou: %v", err)
	}
	if len(pagina.Itens) != 1 {
		t.Fatalf("vieram %d contatos, esperava 1", len(pagina.Itens))
	}

	ct := pagina.Itens[0]
	if ct.Telefone != "5511999990000" || ct.Email != "ze@padaria.com" {
		t.Errorf("contato veio %+v, esperava telefone e e-mail preenchidos", ct)
	}
	if pagina.TemMais {
		t.Error("sem _links.next, TemMais deveria ser falso")
	}
}

// ---------------------------------------------------------------- escritas do agente

func TestAdicionarTagPreservaAsExistentes(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `{"id":7,"name":"Padaria",
					"_embedded":{"tags":[{"id":11,"name":"quente"},{"id":12,"name":"indicação"}]}}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":7}`)
		},
	}))

	if err := cliente.AdicionarTag(context.Background(), 7, "qualificado"); err != nil {
		t.Fatalf("adição de tag falhou: %v", err)
	}
	if grav.total() != 2 {
		t.Fatalf("houve %d requisições, esperava 2 (ler as atuais e reenviar todas)", grav.total())
	}

	patch := grav.em(t, 1)
	if patch.Metodo != http.MethodPatch {
		t.Fatalf("segunda requisição foi %s, esperava PATCH", patch.Metodo)
	}

	var corpo struct {
		Embedded struct {
			Tags []struct {
				ID   int64  `json:"id"`
				Nome string `json:"name"`
			} `json:"tags"`
		} `json:"_embedded"`
	}
	decodificar(t, patch.Corpo, &corpo)

	if len(corpo.Embedded.Tags) != 3 {
		t.Fatalf("o PATCH mandou %d tags, esperava 3 — o Kommo substitui o conjunto e as duas antigas seriam perdidas", len(corpo.Embedded.Tags))
	}
	if corpo.Embedded.Tags[0].ID != 11 || corpo.Embedded.Tags[1].ID != 12 {
		t.Errorf("as tags existentes não voltaram pelo id: %+v", corpo.Embedded.Tags)
	}
	if corpo.Embedded.Tags[2].Nome != "qualificado" {
		t.Errorf("a tag nova veio como %+v, esperava o nome qualificado", corpo.Embedded.Tags[2])
	}
}

func TestAdicionarTagJaPresenteNaoEscreve(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7": func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Errorf("não deveria escrever: a tag já está no card")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":7,"_embedded":{"tags":[{"id":11,"name":"Qualificado"}]}}`)
		},
	}))

	if err := cliente.AdicionarTag(context.Background(), 7, "qualificado"); err != nil {
		t.Fatalf("adição de tag falhou: %v", err)
	}
	if grav.total() != 1 {
		t.Errorf("houve %d requisições, esperava só a leitura", grav.total())
	}
}

func TestAdicionarTagEmCardSemTags(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `{"id":7,"_embedded":{"tags":null}}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":7}`)
		},
	}))

	if err := cliente.AdicionarTag(context.Background(), 7, "qualificado"); err != nil {
		t.Fatalf("adição de tag falhou: %v", err)
	}
	if grav.total() != 2 {
		t.Fatalf("houve %d requisições, esperava 2", grav.total())
	}
}

func TestMoverCardEPreencherCampo(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7": json200(`{"id":7}`),
	}))

	ctx := context.Background()
	if err := cliente.MoverCard(ctx, 7, 100); err != nil {
		t.Fatalf("movimentação falhou: %v", err)
	}
	if err := cliente.PreencherCampo(ctx, 7, 55, "quinta às 14h"); err != nil {
		t.Fatalf("preenchimento falhou: %v", err)
	}

	var mover map[string]any
	decodificar(t, grav.em(t, 0).Corpo, &mover)
	if mover["status_id"] != float64(100) {
		t.Errorf("corpo do MoverCard foi %v, esperava status_id 100", mover)
	}

	var preencher struct {
		Campos []struct {
			ID      int64 `json:"field_id"`
			Valores []struct {
				Valor string `json:"value"`
			} `json:"values"`
		} `json:"custom_fields_values"`
	}
	decodificar(t, grav.em(t, 1).Corpo, &preencher)
	if len(preencher.Campos) != 1 || preencher.Campos[0].ID != 55 {
		t.Fatalf("corpo do PreencherCampo foi %s", grav.em(t, 1).Corpo)
	}
	if preencher.Campos[0].Valores[0].Valor != "quinta às 14h" {
		t.Errorf("valor enviado foi %q", preencher.Campos[0].Valores[0].Valor)
	}
}

// TestMoverCardNaoTrocaDeFunil trava a regra: o PATCH leva SÓ status_id. Mandar
// pipeline_id junto arrastaria o card para outro funil — decisão do time, não da
// IA.
func TestMoverCardNaoTrocaDeFunil(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7": json200(`{"id":7}`),
	}))

	if err := cliente.MoverCard(context.Background(), 7, 100); err != nil {
		t.Fatalf("movimentação falhou: %v", err)
	}
	var corpo map[string]any
	decodificar(t, grav.em(t, 0).Corpo, &corpo)
	if _, tem := corpo["pipeline_id"]; tem {
		t.Errorf("corpo levou pipeline_id (%v) — a IA não troca o card de funil", corpo["pipeline_id"])
	}
	if corpo["status_id"] != float64(100) {
		t.Errorf("status_id enviado foi %v, esperava 100", corpo["status_id"])
	}
}

// TestPreencherCampoMultisselecao: campo de múltipla escolha recebe VÁRIOS
// values. Mandar a lista como valor único gravava lixo (ou nada).
func TestPreencherCampoMultisselecao(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7": json200(`{"id":7}`),
	}))

	if err := cliente.PreencherCampo(context.Background(), 7, 55, []string{"Notebook", "Placa de Vídeo"}); err != nil {
		t.Fatalf("preenchimento falhou: %v", err)
	}
	var corpo struct {
		Campos []struct {
			ID      int64 `json:"field_id"`
			Valores []struct {
				Valor string `json:"value"`
			} `json:"values"`
		} `json:"custom_fields_values"`
	}
	decodificar(t, grav.em(t, 0).Corpo, &corpo)
	if len(corpo.Campos) != 1 || len(corpo.Campos[0].Valores) != 2 {
		t.Fatalf("corpo enviado foi %s", grav.em(t, 0).Corpo)
	}
	if corpo.Campos[0].Valores[0].Valor != "Notebook" || corpo.Campos[0].Valores[1].Valor != "Placa de Vídeo" {
		t.Errorf("valores enviados = %+v", corpo.Campos[0].Valores)
	}
}

// TestCriarNota trava o formato: o Kommo aceita uma LISTA de notas, mesmo para
// uma só, e o texto vai em params.text com note_type "common".
func TestCriarNota(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/7/notes": json200(`[{"id":1}]`),
	}))

	if err := cliente.CriarNota(context.Background(), 7, "Resumo do atendimento"); err != nil {
		t.Fatalf("criação da nota falhou: %v", err)
	}
	var corpo []struct {
		Tipo   string `json:"note_type"`
		Params struct {
			Texto string `json:"text"`
		} `json:"params"`
	}
	decodificar(t, grav.em(t, 0).Corpo, &corpo)
	if len(corpo) != 1 {
		t.Fatalf("corpo enviado foi %s", grav.em(t, 0).Corpo)
	}
	if corpo[0].Tipo != "common" {
		t.Errorf("note_type = %q, queria common", corpo[0].Tipo)
	}
	if corpo[0].Params.Texto != "Resumo do atendimento" {
		t.Errorf("texto = %q", corpo[0].Params.Texto)
	}

	// Nota vazia não vira requisição: seria uma linha em branco no histórico.
	if err := cliente.CriarNota(context.Background(), 7, "   "); err == nil {
		t.Error("nota vazia devia ser recusada")
	}
}

func TestRegistrarWebhook(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/webhooks": json200(`{"id":1}`),
	}))

	err := cliente.RegistrarWebhook(context.Background(), "https://kommohub.test/eventos", []string{"add_lead", "status_lead"})
	if err != nil {
		t.Fatalf("registro falhou: %v", err)
	}

	var corpo struct {
		Destino string   `json:"destination"`
		Eventos []string `json:"settings"`
	}
	decodificar(t, grav.em(t, 0).Corpo, &corpo)
	if corpo.Destino != "https://kommohub.test/eventos" {
		t.Errorf("destino enviado foi %q", corpo.Destino)
	}
	if strings.Join(corpo.Eventos, ",") != "add_lead,status_lead" {
		t.Errorf("eventos enviados foram %v", corpo.Eventos)
	}
}

func TestWebhookSemEventoNaoVaiParaARede(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, json200(`{}`))

	if err := cliente.RegistrarWebhook(context.Background(), "https://kommohub.test", nil); err == nil {
		t.Fatal("esperava erro de validação sem nenhum evento")
	}
	if grav.total() != 0 {
		t.Errorf("houve %d requisições; a validação deveria barrar antes", grav.total())
	}
}

// ---------------------------------------------------------------- etapas e campos por id

// A porta entrega só o id da etapa; o Kommo exige o funil no caminho.
func TestAtualizarEtapaDescobreOFunil(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/pipelines": json200(`{
			"_embedded":{"pipelines":[
				{"id":10,"name":"Vendas","_embedded":{"statuses":[{"id":100,"name":"Novo","pipeline_id":10}]}},
				{"id":20,"name":"Pós-venda","_embedded":{"statuses":[{"id":200,"name":"Ativo","pipeline_id":20}]}}
			]}
		}`),
		"/api/v4/leads/pipelines/20/statuses/200": json200(`{"id":200}`),
	}))

	if err := cliente.AtualizarEtapa(context.Background(), 200, "Renovação", 30); err != nil {
		t.Fatalf("atualização falhou: %v", err)
	}

	patch := grav.em(t, 1)
	if patch.Caminho != "/api/v4/leads/pipelines/20/statuses/200" {
		t.Errorf("PATCH foi para %s, esperava o funil 20", patch.Caminho)
	}

	var corpo map[string]any
	decodificar(t, patch.Corpo, &corpo)
	if corpo["name"] != "Renovação" || corpo["sort"] != float64(30) {
		t.Errorf("corpo enviado foi %v", corpo)
	}
}

func TestEtapaInexistenteViraNaoEncontrado(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/pipelines": json200(`{"_embedded":{"pipelines":[]}}`),
	}))

	err := cliente.ApagarEtapa(context.Background(), 999)
	if !errors.Is(err, account.ErrNaoEncontrado) {
		t.Fatalf("erro foi %v, esperava ErrNaoEncontrado", err)
	}
}

// A porta também entrega só o id do campo, e as rotas do Kommo são por entidade.
func TestAtualizarCampoDescobreAEntidade(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/leads/custom_fields/55": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		},
		"/api/v4/contacts/custom_fields/55": json200(`{"id":55,"name":"CPF","type":"text"}`),
	}))

	if err := cliente.AtualizarCampo(context.Background(), 55, "CPF do titular", true); err != nil {
		t.Fatalf("atualização falhou: %v", err)
	}

	ultima := grav.em(t, grav.total()-1)
	if ultima.Metodo != http.MethodPatch || ultima.Caminho != "/api/v4/contacts/custom_fields/55" {
		t.Fatalf("última requisição foi %s %s, esperava PATCH em contacts", ultima.Metodo, ultima.Caminho)
	}

	var corpo map[string]any
	decodificar(t, ultima.Corpo, &corpo)
	if corpo["name"] != "CPF do titular" || corpo["is_required"] != true {
		t.Errorf("corpo enviado foi %v", corpo)
	}
}

func TestCampoInexistenteEmTodasAsEntidadesViraNaoEncontrado(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	err := cliente.ApagarCampo(context.Background(), 55)
	if !errors.Is(err, account.ErrNaoEncontrado) {
		t.Fatalf("erro foi %v, esperava ErrNaoEncontrado", err)
	}
}

func TestEntidadeDesconhecidaNaoVaiParaARede(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, json200(`{}`))

	if _, err := cliente.ListarCampos(context.Background(), account.Entidade("pedido")); err == nil {
		t.Fatal("esperava erro para entidade que não existe no Kommo")
	}
	if grav.total() != 0 {
		t.Errorf("houve %d requisições, esperava 0", grav.total())
	}
}

// ---------------------------------------------------------------- teste de conexão

func TestTestarMontaORetrato(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/account": json200(`{"id":1,"name":"Padaria do Zé","subdomain":"padaria"}`),
		"/api/v4/users":   json200(`{"_total_items":4,"_embedded":{"users":[{"id":1}]}}`),
		"/api/v4/leads":   json200(`{"_total_items":137,"_embedded":{"leads":[{"id":1}]}}`),
	}))

	retrato, err := cliente.Testar(context.Background())
	if err != nil {
		t.Fatalf("teste de conexão falhou: %v", err)
	}

	esperado := account.Retrato{Nome: "Padaria do Zé", Subdominio: "padaria", Usuarios: 4, Leads: 137}
	if retrato != esperado {
		t.Fatalf("retrato veio %+v, esperava %+v", retrato, esperado)
	}
	if grav.total() != 3 {
		t.Errorf("houve %d requisições, esperava 3", grav.total())
	}
}

func TestTestarComTokenRecusadoNaoSegueAdiante(t *testing.T) {
	cliente, grav, _ := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	if _, err := cliente.Testar(context.Background()); !errors.Is(err, account.ErrTokenRecusado) {
		t.Fatalf("erro foi %v, esperava ErrTokenRecusado", err)
	}
	if grav.total() != 1 {
		t.Errorf("houve %d requisições depois do 401, esperava parar na primeira", grav.total())
	}
}

// Conta recém-criada não tem lead nenhum: o Kommo responde 204 e isso é zero,
// não falha de conexão.
func TestTestarComContaVaziaNaoQuebra(t *testing.T) {
	cliente, _, _ := novoAmbiente(t, roteador(t, map[string]http.HandlerFunc{
		"/api/v4/account": json200(`{"name":"Nova","subdomain":"nova"}`),
		"/api/v4/users":   json200(`{"_total_items":1,"_embedded":{"users":[{"id":1}]}}`),
		"/api/v4/leads": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		},
	}))

	retrato, err := cliente.Testar(context.Background())
	if err != nil {
		t.Fatalf("conta sem leads virou erro: %v", err)
	}
	if retrato.Leads != 0 || retrato.Usuarios != 1 {
		t.Errorf("retrato veio %+v", retrato)
	}
}

// ---------------------------------------------------------------- rate limit

func TestBaldeEhConsumidoACadaRequisicao(t *testing.T) {
	cliente, _, mr := novoAmbiente(t, json200(`{"_embedded":{"pipelines":[]}}`))

	if mr.Exists(chaveDoBalde) {
		t.Fatalf("o balde %s já existia antes de qualquer chamada", chaveDoBalde)
	}

	if _, err := cliente.ListarFunis(context.Background()); err != nil {
		t.Fatalf("listagem falhou: %v", err)
	}
	if !mr.Exists(chaveDoBalde) {
		t.Fatalf("o balde %s não foi tocado; o limitador não está no caminho da requisição", chaveDoBalde)
	}

	depoisDeUma := tokensDoBalde(t, mr)
	if depoisDeUma >= ratelimit.KommoPorConta.Burst {
		t.Fatalf("o balde ficou com %v tokens de %v; nenhum foi consumido", depoisDeUma, ratelimit.KommoPorConta.Burst)
	}

	if _, err := cliente.ListarFunis(context.Background()); err != nil {
		t.Fatalf("segunda listagem falhou: %v", err)
	}
	if depoisDeDuas := tokensDoBalde(t, mr); depoisDeDuas >= depoisDeUma {
		t.Errorf("o balde foi de %v para %v; a segunda requisição não consumiu token", depoisDeUma, depoisDeDuas)
	}
}

// Com o balde vazio, a requisição nem chega a sair — que é o ponto: o 429 do
// Kommo é evitado esperando, não tratando depois.
func TestBaldeVazioSeguraARequisicao(t *testing.T) {
	cliente, grav, mr := novoAmbiente(t, json200(`{"_embedded":{"pipelines":[]}}`))

	mr.HSet(chaveDoBalde, "tokens", "0", "ts", fmt.Sprintf("%.6f", float64(time.Now().UnixNano())/float64(time.Second)))

	ctx, cancelar := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancelar()

	_, err := cliente.ListarFunis(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("erro foi %v, esperava a espera no limitador estourar o contexto", err)
	}
	if grav.total() != 0 {
		t.Errorf("houve %d requisições com o balde vazio, esperava 0", grav.total())
	}
}

// As retentativas também passam pelo balde: uma rajada de retries é o que
// transforma um 429 isolado em bloqueio prolongado.
func TestRetentativaTambemConsomeToken(t *testing.T) {
	var mu sync.Mutex
	chamadas := 0

	cliente, _, mr := novoAmbiente(t, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		chamadas++
		n := chamadas
		mu.Unlock()

		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"_embedded":{"pipelines":[]}}`)
	})

	if _, err := cliente.ListarFunis(context.Background()); err != nil {
		t.Fatalf("listagem falhou: %v", err)
	}

	// Duas idas ao Kommo, dois tokens a menos (a recarga em milissegundos é
	// desprezível perto de um token inteiro).
	if restante := tokensDoBalde(t, mr); restante > ratelimit.KommoPorConta.Burst-1.5 {
		t.Errorf("sobraram %v tokens de %v; a retentativa não passou pelo balde",
			restante, ratelimit.KommoPorConta.Burst)
	}
}

func tokensDoBalde(t *testing.T, mr *miniredis.Miniredis) float64 {
	t.Helper()

	bruto := mr.HGet(chaveDoBalde, "tokens")
	if bruto == "" {
		t.Fatalf("o balde %s não tem o campo tokens", chaveDoBalde)
	}

	var tokens float64
	if _, err := fmt.Sscanf(bruto, "%g", &tokens); err != nil {
		t.Fatalf("saldo do balde ilegível (%q): %v", bruto, err)
	}
	return tokens
}

// ---------------------------------------------------------------- Retry-After

func TestRetryAfterAceitaSegundosEData(t *testing.T) {
	casos := []struct {
		nota      string
		cabecalho string
		minimo    time.Duration
		maximo    time.Duration
	}{
		{"vazio", "", 0, 0},
		{"segundos", "3", 3 * time.Second, 3 * time.Second},
		{"zero", "0", 0, 0},
		{"lixo", "amanhã", 0, 0},
		{"data no passado", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat), 0, 0},
		{"data no futuro", time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat), 25 * time.Second, 31 * time.Second},
	}

	for _, c := range casos {
		t.Run(c.nota, func(t *testing.T) {
			got := retryAfter(c.cabecalho)
			if got < c.minimo || got > c.maximo {
				t.Errorf("retryAfter(%q) = %s, esperava entre %s e %s", c.cabecalho, got, c.minimo, c.maximo)
			}
		})
	}
}

// TestBaldeLocalSeguraRajadaSemRedis é a rede que faltava em produção.
//
// Sem Redis, ratelimit.Limiter.Wait devolve nil na hora: uma varredura de
// centenas de conversas disparava requisições em rajada e levava 429 do Kommo,
// que corta em torno de 7 req/s por conta.
func TestBaldeLocalSeguraRajadaSemRedis(t *testing.T) {
	grav := &gravador{}
	srv := httptest.NewServer(grav.envolver(json200(`{"_embedded":{"pipelines":[]}}`)))
	t.Cleanup(srv.Close)

	// nil no limitador = exatamente o que produção monta hoje.
	c := New("teste", "token", nil, contaDeTeste, nil)
	c.base = srv.URL + "/api/v4"

	if c.local == nil {
		t.Fatal("sem Redis, o cliente precisa cair no balde em memória")
	}

	// A rajada (Burst) passa direto; o excedente é segurado. Com Rate=5/s, a
	// requisição seguinte à rajada espera ~200ms.
	ctx := context.Background()
	for i := 0; i < int(ratelimit.KommoPorConta.Burst); i++ {
		if _, err := c.ListarFunis(ctx); err != nil {
			t.Fatalf("requisição %d da rajada falhou: %v", i, err)
		}
	}
	inicio := time.Now()
	if _, err := c.ListarFunis(ctx); err != nil {
		t.Fatalf("requisição após a rajada falhou: %v", err)
	}
	if esperou := time.Since(inicio); esperou < 100*time.Millisecond {
		t.Errorf("passou em %s depois de esgotar a rajada; o balde não segurou", esperou)
	}
}

// TestBaldeLocalRespeitaCancelamento: esperar vaga não pode ignorar o contexto —
// um deploy no meio de uma varredura precisa conseguir parar.
func TestBaldeLocalRespeitaCancelamento(t *testing.T) {
	c := New("teste", "token", nil, contaDeTeste, nil)
	c.local = rate.NewLimiter(rate.Limit(0.001), 0) // nunca libera

	ctx, cancelar := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelar()
	if err := c.aguardarVaga(ctx); err == nil {
		t.Error("aguardarVaga devia respeitar o cancelamento do contexto")
	}
}
