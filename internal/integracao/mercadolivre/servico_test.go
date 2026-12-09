package mercadolivre

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/ml"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo/contrato"
	"github.com/agenciabs7/kommohub/internal/migrador"
)

// O serviço do Mercado Livre contra um Mercado Livre falso (que fala OAuth com
// PKCE e refresh rotativo) e um núcleo falso (que exige a assinatura e guarda
// o que recebeu). Banco real com o schema de produção mais o do serviço.

var segredoNucleo = "segredo-entre-o-nucleo-e-o-servico-de-teste-123"

// ---------------------------------------------------------------- banco

var (
	umaVez    sync.Once
	poolTeste *pgxpool.Pool
	erroTeste error
)

func bancoDoServico(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("VARREDURA_TEST_DB")
	if dsn == "" {
		if testing.Short() {
			t.Skip("teste de banco: rode sem -short, ou defina VARREDURA_TEST_DB")
		}
		t.Fatal("teste de banco sem VARREDURA_TEST_DB definida")
	}
	umaVez.Do(func() {
		ctx := context.Background()
		ms, err := Migracoes()
		if err != nil {
			erroTeste = err
			return
		}
		b, err := migrador.AbrirPara(ctx, dsn, Destino)
		if err != nil {
			erroTeste = err
			return
		}
		defer b.Close(ctx)
		if _, err := b.Aplicar(ctx, ms, migrador.Opcoes{Origem: "teste"}); err != nil {
			erroTeste = err
			return
		}
		poolTeste, erroTeste = pgxpool.New(ctx, dsn)
	})
	if erroTeste != nil {
		t.Fatalf("banco de teste: %v", erroTeste)
	}
	return poolTeste
}

func contar(t *testing.T, p *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := p.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("contar (%s): %v", sql, err)
	}
	return n
}

// ---------------------------------------------------------------- o Mercado Livre falso

type mlFalso struct {
	*httptest.Server
	mu        sync.Mutex
	desafios  map[string]string // código → code_challenge
	access    string
	refresh   string
	revogado  bool
	renovacao int
	chamadas  map[string]int
	clientID  string
	segredo   string

	// As perguntas do vendedor, como a API as devolve (por id), e as
	// respostas que chegaram por POST /answers. recusarResposta, quando não
	// zero, é o HTTP que /answers devolve.
	perguntas       map[string]map[string]any
	respostas       []map[string]any
	recusarResposta int

	// As vendas: o pacote (comprador e pedido), a conversa dele e as
	// mensagens que o vendedor mandou por POST.
	pacotes map[string]*pacoteFalso
	// pedidos são as vendas do tópico orders_v2, por id, como a API devolve.
	pedidos         map[string]map[string]any
	enviadasPV      []map[string]any
	recusarPosVenda int

	// anuncios são os anúncios dos vendedores, por id, como a API devolve;
	// descricoes, o texto de cada um. Sem anúncio aqui, GET /items/{id}
	// devolve o anúncio fixo da pergunta.
	anuncios   map[string]map[string]any
	descricoes map[string]string
}

// pacoteFalso é uma venda com a conversa dela.
type pacoteFalso struct {
	comprador    int64
	apelido      string
	intermediada bool
	bloqueio     string // substatus; vazio = ativa
	naoLida      bool
	mensagens    []map[string]any
}

func novoMLFalso(t *testing.T) *mlFalso {
	f := &mlFalso{desafios: map[string]string{}, chamadas: map[string]int{}, perguntas: map[string]map[string]any{},
		pacotes: map[string]*pacoteFalso{}, pedidos: map[string]map[string]any{},
		anuncios: map[string]map[string]any{}, descricoes: map[string]string{}}
	mux := http.NewServeMux()
	autorizado := func(w http.ResponseWriter, r *http.Request) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+f.access {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /questions/search", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var lista []map[string]any
		for _, p := range f.perguntas {
			if p["status"] == r.URL.Query().Get("status") {
				lista = append(lista, p)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": len(lista), "limit": 50, "questions": lista})
	})
	mux.HandleFunc("GET /questions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		p, ok := f.perguntas[r.PathValue("id")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found","message":"Question not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(p)
	})
	mux.HandleFunc("POST /answers", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		var corpo map[string]any
		_ = json.NewDecoder(r.Body).Decode(&corpo)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.recusarResposta != 0 {
			w.WriteHeader(f.recusarResposta)
			_, _ = w.Write([]byte(`{"error":"invalid_question","message":"A pergunta é inválida."}`))
			return
		}
		id := fmt.Sprint(int64(corpo["question_id"].(float64)))
		p := f.perguntas[id]
		if p == nil || p["status"] != "UNANSWERED" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_question","message":"A pergunta é inválida."}`))
			return
		}
		f.respostas = append(f.respostas, corpo)
		p["status"] = "ANSWERED"
		p["answer"] = map[string]any{"text": corpo["text"], "status": "ACTIVE", "date_created": "2026-10-16T15:00:00.000-03:00"}
		_ = json.NewEncoder(w).Encode(p)
	})
	mux.HandleFunc("GET /messages/unread", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var res []map[string]any
		for id, p := range f.pacotes {
			if p.naoLida {
				res = append(res, map[string]any{"resource": "/packs/" + id + "/sellers/123456789", "count": 1})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"user_id": 123456789, "results": res})
	})
	mux.HandleFunc("GET /messages/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for pack, p := range f.pacotes {
			for _, m := range p.mensagens {
				if m["id"] == r.PathValue("id") {
					c := map[string]any{}
					for k, v := range m {
						c[k] = v
					}
					c["message_resources"] = []any{map[string]any{"id": pack, "name": "packs"}, map[string]any{"id": "123456789", "name": "sellers"}}
					_ = json.NewEncoder(w).Encode(map[string]any{"messages": []any{c}})
					return
				}
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not_found","message":"message not found"}`))
	})
	conversaDoPacote := func(pack string, p *pacoteFalso) map[string]any {
		caminho := "/packs/" + pack + "/sellers/123456789"
		if p.intermediada {
			caminho += "/conversations/resale-seller"
		}
		status := map[string]any{"path": caminho, "status": "active", "substatus": nil, "status_date": "2026-10-16T12:00:00.000Z"}
		if p.bloqueio != "" {
			status["status"], status["substatus"] = "blocked", p.bloqueio
		}
		return map[string]any{"conversation_status": status, "messages": p.mensagens, "seller_max_message_length": 350}
	}
	mux.HandleFunc("GET /messages/packs/{pack}/sellers/{seller}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		p, ok := f.pacotes[r.PathValue("pack")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(conversaDoPacote(r.PathValue("pack"), p))
	})
	mux.HandleFunc("POST /messages/packs/{pack}/sellers/{seller}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		var corpo map[string]any
		_ = json.NewDecoder(r.Body).Decode(&corpo)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.recusarPosVenda != 0 {
			w.WriteHeader(f.recusarPosVenda)
			_, _ = w.Write([]byte(`{"status_code":403,"code":"forbidden","message":"blocked_conversation_send_message_forbidden"}`))
			return
		}
		p := f.pacotes[r.PathValue("pack")]
		id := fmt.Sprintf("msg-vendedor-%d", len(f.enviadasPV)+1)
		f.enviadasPV = append(f.enviadasPV, corpo)
		p.mensagens = append(p.mensagens, map[string]any{
			"id": id, "from": map[string]any{"user_id": "123456789"}, "status": "available", "text": corpo["text"],
			"message_date": map[string]any{"created": "2026-10-16T15:00:00.000Z"},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "available"})
	})
	mux.HandleFunc("GET /packs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		p, ok := f.pacotes[r.PathValue("id")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%s,"status":"released","buyer":{"id":%d},"orders":[{"id":"pedido-%s"}]}`, r.PathValue("id"), p.comprador, r.PathValue("id"))
	})
	mux.HandleFunc("GET /orders/search", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var res []map[string]any
		for _, p := range f.pedidos {
			res = append(res, map[string]any{"id": p["id"], "status": p["status"]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": res})
	})
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		pack, _ := strings.CutPrefix(r.PathValue("id"), "pedido-")
		f.mu.Lock()
		defer f.mu.Unlock()
		if p, ok := f.pedidos[r.PathValue("id")]; ok {
			_ = json.NewEncoder(w).Encode(p)
			return
		}
		p, ok := f.pacotes[pack]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"buyer":{"id":%d,"nickname":%q},"total_amount":159.8,"currency_id":"BRL",`+
			`"order_items":[{"item":{"id":"MLB4012345678","title":"Colchão Casal Molas"},"quantity":2,"unit_price":79.9}]}`,
			r.PathValue("id"), p.comprador, p.apelido)
	})
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%s,"nickname":"COMPRADOR_%s"}`, r.PathValue("id"), r.PathValue("id"))
	})
	// A varredura dos anúncios ativos do vendedor, dois por página, com o
	// scroll_id da página seguinte — como o search_type=scan.
	mux.HandleFunc("GET /users/{id}/items/search", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		if r.URL.Query().Get("search_type") != "scan" || r.URL.Query().Get("status") != "active" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		var ativos []string
		for id, a := range f.anuncios {
			if a["status"] == "active" && fmt.Sprint(a["seller_id"]) == r.PathValue("id") {
				ativos = append(ativos, id)
			}
		}
		f.mu.Unlock()
		sort.Strings(ativos)
		pagina := 0
		if s := r.URL.Query().Get("scroll_id"); s != "" {
			_, _ = fmt.Sscanf(s, "pagina-%d", &pagina)
		}
		ini := min(pagina*2, len(ativos))
		fim := min(ini+2, len(ativos))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": ativos[ini:fim], "scroll_id": fmt.Sprintf("pagina-%d", pagina+1),
		})
	})
	// O multiget: até 20 ids, cada um com o código do próprio resultado.
	mux.HandleFunc("GET /items", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		ids := strings.Split(r.URL.Query().Get("ids"), ",")
		if len(ids) > 20 || r.URL.Query().Get("attributes") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		var out []any
		for _, id := range ids {
			if a, ok := f.anuncios[id]; ok {
				out = append(out, map[string]any{"code": 200, "body": a})
			} else {
				out = append(out, map[string]any{"code": 404, "body": map[string]any{"error": "not_found"}})
			}
		}
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /items/{id}/description", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		d, ok := f.descricoes[r.PathValue("id")]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"plain_text": d})
	})
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		f.mu.Lock()
		a, ok := f.anuncios[r.PathValue("id")]
		f.mu.Unlock()
		if ok {
			_ = json.NewEncoder(w).Encode(a)
			return
		}
		if strings.HasPrefix(r.PathValue("id"), "MLB9") {
			w.WriteHeader(http.StatusNotFound) // anúncio do catálogo que saiu do ar
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"title":"Chácara 1.850 m² · Serra Azul","price":79900,"currency_id":"BRL",`+
			`"available_quantity":1,"permalink":"https://produto.mercadolivre.com.br/%s","secure_thumbnail":"https://http2.mlstatic.com/D_1-I.jpg"}`,
			r.PathValue("id"), r.PathValue("id"))
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		recusar := func(codigo string) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":%q,"message":"recusado pelo falso"}`, codigo)
		}
		if r.Form.Get("client_id") != f.clientID || r.Form.Get("client_secret") != f.segredo {
			recusar("invalid_client")
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			desafio, ok := f.desafios[r.Form.Get("code")]
			soma := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(soma[:]) != desafio {
				recusar("invalid_grant") // sem o verificador certo, o código não vale
				return
			}
			delete(f.desafios, r.Form.Get("code"))
			f.renovacao++
		case "refresh_token":
			// O refresh é de uso único: o velho deixa de valer na hora.
			if f.revogado || r.Form.Get("refresh_token") != f.refresh {
				recusar("invalid_grant")
				return
			}
			f.renovacao++
		default:
			recusar("unsupported_grant_type")
			return
		}
		f.access = fmt.Sprintf("access-%d", f.renovacao)
		f.refresh = fmt.Sprintf("refresh-%d", f.renovacao)
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"expires_in":10800,"user_id":123456789}`, f.access, f.refresh)
	})
	mux.HandleFunc("GET /users/me", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		atual := f.access
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+atual {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"id":123456789,"nickname":"TERRANOBRE_IMOVEIS","first_name":"Terra","last_name":"Nobre"}`))
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.chamadas[r.URL.Path]++
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

// perguntar põe uma pergunta sem resposta no vendedor 123456789.
func (f *mlFalso) perguntar(id int64, texto string, comprador int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.perguntas[fmt.Sprint(id)] = map[string]any{
		"id": id, "seller_id": 123456789, "item_id": "MLB4012345678", "status": "UNANSWERED",
		"text": texto, "date_created": "2026-10-16T13:41:00.000-03:00", "answer": nil,
		"from": map[string]any{"id": comprador},
	}
}

// mudar troca campos de uma pergunta (status, resposta).
func (f *mlFalso) mudar(id int64, campos map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, v := range campos {
		f.perguntas[fmt.Sprint(id)][k] = v
	}
}

// vender cria uma venda com o comprador e, quando dado, a primeira mensagem
// dele (que chega pelo agente nas conversas intermediadas).
func (f *mlFalso) vender(pack string, comprador int64, intermediada bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pacotes[pack] = &pacoteFalso{comprador: comprador, apelido: fmt.Sprintf("COMPRADOR_%d", comprador), intermediada: intermediada}
}

// escrever põe uma mensagem na conversa da venda, de quem é dado (o comprador,
// o agente ou o vendedor).
func (f *mlFalso) escrever(pack, id string, de int64, texto, quando string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.pacotes[pack]
	p.naoLida = true
	p.mensagens = append(p.mensagens, map[string]any{
		"id": id, "from": map[string]any{"user_id": de}, "status": "available", "text": texto,
		"message_date": map[string]any{"created": quando},
	})
}

func (f *mlFalso) bloquear(pack, substatus string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pacotes[pack].bloqueio = substatus
}

// venderPedido põe um pedido do vendedor 123456789 no status dado.
func (f *mlFalso) venderPedido(id string, comprador int64, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pedidos[id] = map[string]any{
		"id": id, "status": status, "date_created": "2026-10-16T13:41:00.000-03:00",
		"total_amount": 159.8, "currency_id": "BRL", "pack_id": nil,
		"buyer": map[string]any{"id": comprador}, "seller": map[string]any{"id": 123456789},
		"order_items": []any{map[string]any{
			"item": map[string]any{"id": "MLB4012345678", "title": "Colchão Casal Molas"}, "quantity": 2, "unit_price": 79.9,
		}},
	}
}

// anunciar põe (ou muda) um anúncio do vendedor 123456789: ativo, novo, em
// reais, com o que campos disser por cima.
func (f *mlFalso) anunciar(id string, campos map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.anuncios[id]
	if !ok {
		a = map[string]any{
			"id": id, "seller_id": 123456789, "status": "active", "currency_id": "BRL", "condition": "new",
			"permalink": "https://produto.mercadolivre.com.br/" + id, "secure_thumbnail": "https://http2.mlstatic.com/" + id + ".jpg",
		}
		f.anuncios[id] = a
	}
	for k, v := range campos {
		a[k] = v
	}
}

func (f *mlFalso) tirarDoAr(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.anuncios, id)
}

func (f *mlFalso) vezes(caminho string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chamadas[caminho]
}

func (f *mlFalso) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.chamadas {
		n += c
	}
	return n
}

// ---------------------------------------------------------------- o núcleo falso

type nucleoFalso struct {
	*httptest.Server
	mu      sync.Mutex
	caido   bool
	eventos []protocolo.Evento
	recusas int
}

func novoNucleoFalso(t *testing.T) *nucleoFalso {
	n := &nucleoFalso{}
	n.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.caido {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/webhooks/integracoes/mercadolivre" ||
			protocolo.Conferir([]byte(segredoNucleo), r.Method, r.URL.Path, r.Header.Get(protocolo.CabecalhoTimestamp),
				r.Header.Get(protocolo.CabecalhoAssinatura), corpo, time.Now()) != nil {
			n.recusas++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ev protocolo.Evento
		_ = json.Unmarshal(corpo, &ev)
		n.eventos = append(n.eventos, ev)
	}))
	t.Cleanup(n.Close)
	return n
}

func (n *nucleoFalso) recebidos() []protocolo.Evento {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]protocolo.Evento(nil), n.eventos...)
}

func (n *nucleoFalso) derrubar(caido bool) { n.mu.Lock(); n.caido = caido; n.mu.Unlock() }

// ---------------------------------------------------------------- o serviço montado

type cena struct {
	t       *testing.T
	pool    *pgxpool.Pool
	svc     *Servico
	ml      *mlFalso
	nucleo  *nucleoFalso
	publico *httptest.Server
	interno *protocolo.Cliente
	// internoURL é o endereço da porta interna, que o cliente MCP alcança.
	internoURL string
	conta      uuid.UUID
	cfg        Config
}

func novaCena(t *testing.T) *cena {
	t.Helper()
	pool := bancoDoServico(t)
	c := &cena{t: t, pool: pool, ml: novoMLFalso(t), nucleo: novoNucleoFalso(t), conta: uuid.New()}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Conta do ML','')`, c.conta); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id=$1`, c.conta) })

	c.cfg = Config{
		NucleoURL: c.nucleo.URL, SegredoNucleo: segredoNucleo,
		ChaveSegredos: hex.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		URLPublica:    "https://painel.teste/integracao-mercadolivre", URLPainel: "https://painel.teste",
	}
	if err := c.cfg.validar(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc, err := Novo(c.cfg, pool, log, ComML(ml.Novo(ml.ComBase(c.ml.URL, c.ml.URL))))
	if err != nil {
		t.Fatal(err)
	}
	c.svc = svc
	c.publico = httptest.NewServer(svc.RotasPublicas())
	t.Cleanup(c.publico.Close)
	interno := httptest.NewServer(svc.RotasInternas())
	t.Cleanup(interno.Close)
	c.interno = protocolo.NovoCliente(interno.URL, []byte(segredoNucleo), nil)
	c.internoURL = interno.URL
	return c
}

func (c *cena) rota(modelo string, partes ...any) string {
	return protocolo.Rota(modelo, append([]any{c.conta}, partes...)...)
}

// cadastrarApp grava o app da conta e põe as mesmas credenciais no falso.
func (c *cena) cadastrarApp() protocolo.App {
	c.t.Helper()
	c.ml.mu.Lock()
	c.ml.clientID, c.ml.segredo = "5821930476153", "segredo-do-app-no-devcenter"
	c.ml.mu.Unlock()
	var app protocolo.App
	if err := c.interno.Fazer(context.Background(), http.MethodPut, c.rota(protocolo.RotaApp),
		protocolo.AppEntrada{ClientID: "5821930476153", Segredo: "segredo-do-app-no-devcenter"}, &app); err != nil {
		c.t.Fatalf("gravar app: %v", err)
	}
	return app
}

// autorizar faz o caminho do vendedor: pede a URL, "autoriza" no Mercado
// Livre falso e volta pelo retorno. Devolve o Location do redirecionamento.
func (c *cena) autorizar() (*url.URL, string) {
	c.t.Helper()
	var con protocolo.URLDeConexao
	if err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaConectar), nil, &con); err != nil {
		c.t.Fatalf("conectar: %v", err)
	}
	u, _ := url.Parse(con.URL)
	q := u.Query()
	c.ml.mu.Lock()
	c.ml.desafios["codigo-bom"] = q.Get("code_challenge")
	c.ml.mu.Unlock()
	return u, c.voltar("code=codigo-bom&state=" + url.QueryEscape(q.Get("state")))
}

func (c *cena) voltar(consulta string) string {
	c.t.Helper()
	cli := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cli.Get(c.publico.URL + "/integracao-mercadolivre/oauth/retorno?" + consulta)
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		c.t.Fatalf("retorno = %d, queria 302", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func (c *cena) conexao() (uuid.UUID, []byte) {
	c.t.Helper()
	var id uuid.UUID
	var access []byte
	if err := c.pool.QueryRow(context.Background(),
		`SELECT id, access FROM integracao_mercadolivre.conexoes WHERE account_id=$1`, c.conta).Scan(&id, &access); err != nil {
		c.t.Fatalf("conexão: %v", err)
	}
	return id, access
}

// ---------------------------------------------------------------- os testes

func TestManifestoEAssinaturaDasRotasInternas(t *testing.T) {
	c := novaCena(t)
	interno := httptest.NewServer(c.svc.RotasInternas())
	defer interno.Close()

	resp, err := http.Get(interno.URL + protocolo.RotaManifesto)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("manifesto sem assinatura = %d, queria 401", resp.StatusCode)
	}

	var m protocolo.Manifesto
	if err := c.interno.Fazer(context.Background(), http.MethodGet, protocolo.RotaManifesto, nil, &m); err != nil {
		t.Fatal(err)
	}
	// O manifesto que o serviço declara é o do contrato: o núcleo e os testes
	// dele leem a fixture.
	var daFixture, doServico any
	_ = json.Unmarshal(contrato.Fixture("manifesto"), &daFixture)
	b, _ := json.Marshal(m)
	_ = json.Unmarshal(b, &doServico)
	if !reflect.DeepEqual(daFixture, doServico) {
		t.Errorf("manifesto do serviço difere da fixture do contrato:\n%s", b)
	}
}

func TestConectarComPKCEGuardaTokensSeladosEAvisaONucleo(t *testing.T) {
	c := novaCena(t)
	app := c.cadastrarApp()
	if !app.Configurado || app.SegredoDica == "" || strings.Contains(app.SegredoDica, "devcenter") ||
		app.URLDeRetorno != "https://painel.teste/integracao-mercadolivre/oauth/retorno" ||
		app.URLDeNotificacoes != "https://painel.teste/integracao-mercadolivre/notificacoes/"+c.conta.String() {
		t.Fatalf("app = %+v", app)
	}

	u, destino := c.autorizar()
	q := u.Query()
	if q.Get("client_id") != "5821930476153" || q.Get("redirect_uri") != app.URLDeRetorno ||
		q.Get("code_challenge_method") != "S256" || len(q.Get("state")) != 64 {
		t.Errorf("URL de autorização = %s", u)
	}
	if destino != "https://painel.teste/integracoes?conectado=1&integracao=mercadolivre" {
		t.Fatalf("volta ao painel = %q", destino)
	}

	_, access := c.conexao()
	if len(access) == 0 || bytes.Contains(access, []byte("access-")) {
		t.Errorf("o token não está selado: %q", access)
	}
	evs := c.nucleo.recebidos()
	if len(evs) != 1 || evs[0].Tipo != protocolo.EventoConexao || evs[0].ContaExterna != "123456789" ||
		evs[0].Conexao.Status != protocolo.ConexaoConectada || evs[0].Conexao.Usuario != "TERRANOBRE_IMOVEIS" || evs[0].ContaID != c.conta {
		t.Fatalf("o núcleo recebeu = %+v", evs)
	}

	// O state é de uso único: voltar de novo com ele não conecta nada.
	if destino := c.voltar("code=codigo-bom&state=" + url.QueryEscape(q.Get("state"))); !strings.Contains(destino, "erro=estado_invalido") {
		t.Errorf("state reaproveitado = %q", destino)
	}
}

func TestRetornoSemAutorizacaoValidaVoltaComErro(t *testing.T) {
	c := novaCena(t)
	c.cadastrarApp()
	if d := c.voltar("code=x&state=" + strings.Repeat("a", 64)); !strings.Contains(d, "erro=estado_invalido") {
		t.Errorf("state inventado = %q", d)
	}
	if d := c.voltar("error=access_denied&state=x"); !strings.Contains(d, "erro=autorizacao_negada") {
		t.Errorf("vendedor negou = %q", d)
	}
	// Sem o verificador certo o Mercado Livre não troca o código: um código
	// roubado do navegador não vale.
	var con protocolo.URLDeConexao
	_ = c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaConectar), nil, &con)
	u, _ := url.Parse(con.URL)
	c.ml.mu.Lock()
	c.ml.desafios["codigo-roubado"] = "desafio-de-outra-pessoa"
	c.ml.mu.Unlock()
	if d := c.voltar("code=codigo-roubado&state=" + u.Query().Get("state")); !strings.Contains(d, "erro=troca_recusada") {
		t.Errorf("código com outro verificador = %q", d)
	}
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.conexoes WHERE account_id=$1`, c.conta); n != 0 {
		t.Errorf("conexões = %d, queria 0", n)
	}
}

func TestNotificacaoEUmInsertSemChamarOMercadoLivre(t *testing.T) {
	c := novaCena(t)
	corpo := `{"resource":"/questions/13457123","user_id":123456789,"topic":"questions","application_id":5821930476153,"attempts":1,"sent":"2026-10-16T13:41:00.000Z","received":"2026-10-16T13:41:00.000Z"}`
	notificar := func(b string) time.Duration {
		inicio := time.Now()
		resp, err := http.Post(c.publico.URL+"/integracao-mercadolivre/notificacoes/"+c.conta.String(), "application/json", strings.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("notificação = %d, queria 200 sempre", resp.StatusCode)
		}
		return time.Since(inicio)
	}
	if d := notificar(corpo); d > 500*time.Millisecond {
		t.Errorf("o ack levou %s; o Mercado Livre exige até 500 ms", d)
	}
	notificar(corpo)              // a reentrega é a mesma notificação
	notificar(`{"isso":"não é"}`) // lixo: 200 e nada
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.notificacoes WHERE account_id=$1`, c.conta); n != 1 {
		t.Errorf("notificações anotadas = %d, queria 1", n)
	}
	if n := c.ml.total(); n != 0 {
		t.Errorf("o ack chamou o Mercado Livre %d vez(es)", n)
	}
	// Sem a conexão do vendedor, o processamento descarta com o motivo.
	c.svc.processarNotificacoes(context.Background())
	var status, erro string
	_ = c.pool.QueryRow(context.Background(), `SELECT status, erro FROM integracao_mercadolivre.notificacoes WHERE account_id=$1`, c.conta).Scan(&status, &erro)
	if status != "descartada" || !strings.Contains(erro, "não está conectado") {
		t.Errorf("notificação de vendedor não conectado = %s (%s)", status, erro)
	}
}

func TestRenovacaoConcorrenteGastaORefreshUmaVez(t *testing.T) {
	c := novaCena(t)
	c.cadastrarApp()
	c.autorizar()
	id, _ := c.conexao()
	if _, err := c.pool.Exec(context.Background(), `UPDATE integracao_mercadolivre.conexoes SET expira_em = now() - interval '1 minute' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	c.ml.mu.Lock()
	antes := c.ml.renovacao
	c.ml.mu.Unlock()

	var wg sync.WaitGroup
	tokens := make([]string, 4)
	erros := make([]error, 4)
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tokens[i], erros[i] = c.svc.tokenDaConexao(context.Background(), id)
		}()
	}
	wg.Wait()
	c.ml.mu.Lock()
	renovou := c.ml.renovacao - antes
	c.ml.mu.Unlock()
	if renovou != 1 {
		t.Fatalf("o refresh foi gasto %d vezes, queria 1 (o segundo derrubaria a conta)", renovou)
	}
	for i := range tokens {
		if erros[i] != nil || tokens[i] != fmt.Sprintf("access-%d", antes+1) {
			t.Errorf("chamada %d: token=%q err=%v", i, tokens[i], erros[i])
		}
	}
}

func TestRefreshRecusadoExpiraAConexaoEAvisaONucleo(t *testing.T) {
	c := novaCena(t)
	c.cadastrarApp()
	c.autorizar()
	id, _ := c.conexao()
	_, _ = c.pool.Exec(context.Background(), `UPDATE integracao_mercadolivre.conexoes SET expira_em = now() WHERE id=$1`, id)
	c.ml.mu.Lock()
	c.ml.revogado = true
	c.ml.mu.Unlock()

	c.svc.renovarVencendo(context.Background())
	c.svc.entregarPendentes(context.Background(), "")

	var status string
	var refresh []byte
	_ = c.pool.QueryRow(context.Background(), `SELECT status, refresh FROM integracao_mercadolivre.conexoes WHERE id=$1`, id).Scan(&status, &refresh)
	if status != protocolo.ConexaoExpirada || refresh != nil {
		t.Errorf("conexão = %s (refresh guardado: %v)", status, refresh != nil)
	}
	evs := c.nucleo.recebidos()
	ult := evs[len(evs)-1]
	if len(evs) != 2 || ult.Conexao.Status != protocolo.ConexaoExpirada || !strings.Contains(ult.Conexao.Motivo, "não aceitou mais") {
		t.Errorf("o núcleo recebeu = %+v", evs)
	}
	// Expirada, não tem token para dar.
	if _, err := c.svc.tokenDaConexao(context.Background(), id); err == nil {
		t.Error("conexão expirada devolveu token")
	}
}

func TestNucleoForaDoArGuardaOEventoEEntregaDepoisNaOrdem(t *testing.T) {
	c := novaCena(t)
	c.cadastrarApp()
	c.nucleo.derrubar(true)
	if destino := func() string { _, d := c.autorizar(); return d }(); !strings.Contains(destino, "conectado=1") {
		t.Fatalf("o vendedor conectou mas a volta disse %q", destino)
	}
	id, _ := c.conexao()
	_, _ = c.pool.Exec(context.Background(), `UPDATE integracao_mercadolivre.conexoes SET expira_em = now() WHERE id=$1`, id)
	c.ml.mu.Lock()
	c.ml.revogado = true
	c.ml.mu.Unlock()
	c.svc.renovarVencendo(context.Background()) // o segundo evento (expirada) entra na fila atrás do primeiro

	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.eventos_saida WHERE account_id=$1 AND status='pendente'`, c.conta); n != 2 {
		t.Fatalf("eventos pendentes = %d, queria 2", n)
	}
	c.nucleo.derrubar(false)
	_, _ = c.pool.Exec(context.Background(), `UPDATE integracao_mercadolivre.eventos_saida SET proxima_em = now() WHERE account_id=$1`, c.conta)
	for c.svc.entregarPendentes(context.Background(), "") > 0 {
	}
	evs := c.nucleo.recebidos()
	if len(evs) != 2 || evs[0].Conexao.Status != protocolo.ConexaoConectada || evs[1].Conexao.Status != protocolo.ConexaoExpirada {
		t.Fatalf("o núcleo recebeu fora de ordem: %+v", evs)
	}
}

func TestRemoverApagaTudoDaConta(t *testing.T) {
	c := novaCena(t)
	c.cadastrarApp()
	c.autorizar()
	resp, _ := http.Post(c.publico.URL+"/notificacoes/"+c.conta.String(), "application/json",
		strings.NewReader(`{"resource":"/orders/1","user_id":123456789,"topic":"orders_v2","received":"x"}`))
	_ = resp.Body.Close()

	if err := c.interno.Fazer(context.Background(), http.MethodDelete, c.rota(protocolo.RotaConta), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, tabela := range []string{"apps", "conexoes", "notificacoes", "eventos_saida", "oauth_pendentes"} {
		if n := contar(t, c.pool, `SELECT count(*) FROM integracao_mercadolivre.`+tabela+` WHERE account_id=$1`, c.conta); n != 0 {
			t.Errorf("%s ficou com %d linha(s) da conta", tabela, n)
		}
	}
}
