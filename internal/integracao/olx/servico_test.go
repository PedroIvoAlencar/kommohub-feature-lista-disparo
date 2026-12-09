package olx

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/integracao/olx/olxapi"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/migrador"
)

// O serviço da OLX contra uma OLX falsa (OAuth, dados do vendedor e os
// cadastros dos três webhooks) e um núcleo falso (que exige a assinatura e
// guarda o que recebeu). Banco real com o schema de produção mais o do
// serviço.

var segredoNucleo = "segredo-entre-o-nucleo-e-o-servico-da-olx-123"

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

// ---------------------------------------------------------------- a OLX falsa

type olxFalsa struct {
	*httptest.Server
	mu       sync.Mutex
	clientID string
	segredo  string
	// codigos: código de autorização → o vendedor que autorizou (e-mail).
	codigos map[string]string
	// tokens: access token → e-mail do vendedor. revogados param de valer.
	tokens    map[string]string
	revogados map[string]bool
	nomes     map[string]string // e-mail → nome

	// Os cadastros de cada vendedor (por e-mail), como a OLX os guarda.
	chat     map[string]string            // URL do chat
	leads    map[string]map[string]string // id → {url, token, vendedor}
	anuncios map[string]map[string]string
	proximo  int

	// recusarAnuncios faz o cadastro dos avisos de anúncio responder 403 —
	// a conta sem o escopo de importação.
	recusarAnuncios bool
	chamadas        map[string]int
}

func novaOLXFalsa(t *testing.T) *olxFalsa {
	f := &olxFalsa{
		codigos: map[string]string{}, tokens: map[string]string{}, revogados: map[string]bool{}, nomes: map[string]string{},
		chat: map[string]string{}, leads: map[string]map[string]string{}, anuncios: map[string]map[string]string{},
		chamadas: map[string]int{},
	}
	mux := http.NewServeMux()
	// vendedor é o dono do token do Authorization — ou 401.
	vendedor := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		email, ok := f.tokens[token]
		if !ok || f.revogados[token] {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"reason":"ACCESS_DENIED","message":"Check the client authentication token"}`))
			return "", false
		}
		return email, true
	}
	ler := func(r *http.Request) map[string]string {
		var m map[string]string
		_ = json.NewDecoder(r.Body).Decode(&m)
		return m
	}

	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		email, ok := f.codigos[r.Form.Get("code")]
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != f.clientID ||
			r.Form.Get("client_secret") != f.segredo || !ok || r.Form.Get("redirect_uri") == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		delete(f.codigos, r.Form.Get("code")) // de uso único
		f.proximo++
		token := fmt.Sprintf("token-olx-%d", f.proximo)
		f.tokens[token] = email
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": token, "token_type": "Bearer"})
	})
	mux.HandleFunc("POST /oauth_api/basic_user_info", func(w http.ResponseWriter, r *http.Request) {
		corpo := ler(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		email, ok := f.tokens[corpo["access_token"]]
		if !ok || f.revogados[corpo["access_token"]] {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"user_name": f.nomes[email], "user_email": email})
	})
	mux.HandleFunc("POST /autoservice/v1/chat", func(w http.ResponseWriter, r *http.Request) {
		email, ok := vendedor(w, r)
		if !ok {
			return
		}
		corpo := ler(r)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.chamadas["chat"]++
		_, existia := f.chat[email]
		f.chat[email] = corpo["webhook"]
		if existia {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("DELETE /autoservice/v1/chat", func(w http.ResponseWriter, r *http.Request) {
		email, ok := vendedor(w, r)
		if !ok {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.chat[email]; !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		delete(f.chat, email)
	})
	cadastros := func(nome string, guarda func() map[string]map[string]string, recusar func() bool) {
		mux.HandleFunc("POST /autoservice/v1/"+nome, func(w http.ResponseWriter, r *http.Request) {
			email, ok := vendedor(w, r)
			if !ok {
				return
			}
			corpo := ler(r)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.chamadas[nome]++
			if recusar() {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"reason":"FORBIDDEN","message":"autoupload scope required"}`))
				return
			}
			f.proximo++
			id := fmt.Sprintf("%s-%d", nome, f.proximo)
			guarda()[id] = map[string]string{"url": corpo["url"], "token": corpo["token"], "vendedor": email, "method": corpo["method"]}
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id, "url": corpo["url"], "token": corpo["token"]})
		})
		mux.HandleFunc("GET /autoservice/v1/"+nome+"/{id}", func(w http.ResponseWriter, r *http.Request) {
			email, ok := vendedor(w, r)
			if !ok {
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			c, ok := guarda()[r.PathValue("id")]
			if !ok || c["vendedor"] != email {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id": r.PathValue("id"), "url": c["url"]})
		})
		mux.HandleFunc("DELETE /autoservice/v1/"+nome+"/{id}", func(w http.ResponseWriter, r *http.Request) {
			email, ok := vendedor(w, r)
			if !ok {
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			c, ok := guarda()[r.PathValue("id")]
			if !ok || c["vendedor"] != email {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(guarda(), r.PathValue("id"))
			w.WriteHeader(http.StatusNoContent)
		})
	}
	cadastros("lead", func() map[string]map[string]string { return f.leads }, func() bool { return false })
	cadastros("notification", func() map[string]map[string]string { return f.anuncios }, func() bool { return f.recusarAnuncios })

	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

// cadastrosDe são o chat, o lead e o aviso de anúncio do vendedor.
func (f *olxFalsa) cadastrosDe(email string) (chat string, leads, anuncios []map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.leads {
		if c["vendedor"] == email {
			leads = append(leads, c)
		}
	}
	for _, c := range f.anuncios {
		if c["vendedor"] == email {
			anuncios = append(anuncios, c)
		}
	}
	return f.chat[email], leads, anuncios
}

func (f *olxFalsa) revogarTudo() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for t := range f.tokens {
		f.revogados[t] = true
	}
}

// ---------------------------------------------------------------- o núcleo falso

type nucleoFalso struct {
	*httptest.Server
	mu      sync.Mutex
	eventos []protocolo.Evento
}

func novoNucleoFalso(t *testing.T) *nucleoFalso {
	n := &nucleoFalso{}
	n.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/webhooks/integracoes/olx" ||
			protocolo.Conferir([]byte(segredoNucleo), r.Method, r.URL.Path, r.Header.Get(protocolo.CabecalhoTimestamp),
				r.Header.Get(protocolo.CabecalhoAssinatura), corpo, time.Now()) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ev protocolo.Evento
		_ = json.Unmarshal(corpo, &ev)
		n.mu.Lock()
		n.eventos = append(n.eventos, ev)
		n.mu.Unlock()
	}))
	t.Cleanup(n.Close)
	return n
}

func (n *nucleoFalso) recebidos() []protocolo.Evento {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]protocolo.Evento(nil), n.eventos...)
}

func (n *nucleoFalso) ultimo(t *testing.T) protocolo.Evento {
	t.Helper()
	evs := n.recebidos()
	if len(evs) == 0 {
		t.Fatal("o núcleo não recebeu nenhum evento")
	}
	return evs[len(evs)-1]
}

// ---------------------------------------------------------------- o serviço montado

type cena struct {
	t       *testing.T
	pool    *pgxpool.Pool
	svc     *Servico
	olx     *olxFalsa
	nucleo  *nucleoFalso
	publico *httptest.Server
	interno *protocolo.Cliente
	conta   uuid.UUID
	cfg     Config
}

// novaCena monta o serviço para uma conta nova. A OLX falsa pode ser a de
// outra cena — é o mesmo vendedor em duas contas.
func novaCena(t *testing.T, f *olxFalsa, ajustar ...func(*Config)) *cena {
	t.Helper()
	pool := bancoDoServico(t)
	if f == nil {
		f = novaOLXFalsa(t)
	}
	c := &cena{t: t, pool: pool, olx: f, nucleo: novoNucleoFalso(t), conta: uuid.New()}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, name, subdomain) VALUES ($1,'Conta da OLX','')`, c.conta); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id=$1`, c.conta) })

	c.cfg = Config{
		NucleoURL: c.nucleo.URL, SegredoNucleo: segredoNucleo,
		ChaveSegredos: hex.EncodeToString(bytes.Repeat([]byte{9}, 32)),
		URLPublica:    "https://painel.teste/integracao-olx", URLPainel: "https://painel.teste",
	}
	for _, a := range ajustar {
		a(&c.cfg)
	}
	if err := c.cfg.validar(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc, err := Novo(c.cfg, pool, log, ComOLX(olxapi.Novo(olxapi.ComBase(f.URL, f.URL))))
	if err != nil {
		t.Fatal(err)
	}
	c.svc = svc
	c.publico = httptest.NewServer(svc.RotasPublicas())
	t.Cleanup(c.publico.Close)
	interno := httptest.NewServer(svc.RotasInternas())
	t.Cleanup(interno.Close)
	c.interno = protocolo.NovoCliente(interno.URL, []byte(segredoNucleo), nil)
	return c
}

func (c *cena) rota(modelo string, partes ...any) string {
	return protocolo.Rota(modelo, append([]any{c.conta}, partes...)...)
}

// cadastrarApp grava o app da conta e põe as mesmas credenciais na falsa.
func (c *cena) cadastrarApp() protocolo.App {
	c.t.Helper()
	c.olx.mu.Lock()
	c.olx.clientID, c.olx.segredo = "kommohub-cliente-teste", "segredo-do-app-que-a-olx-mandou"
	c.olx.mu.Unlock()
	var app protocolo.App
	if err := c.interno.Fazer(context.Background(), http.MethodPut, c.rota(protocolo.RotaApp),
		protocolo.AppEntrada{ClientID: "kommohub-cliente-teste", Segredo: "segredo-do-app-que-a-olx-mandou"}, &app); err != nil {
		c.t.Fatalf("gravar app: %v", err)
	}
	return app
}

// autorizar faz o caminho do vendedor: pede a URL, "autoriza" na OLX falsa e
// volta pelo retorno. Devolve a URL da tela e o Location da volta.
func (c *cena) autorizar(email, nome string) (*url.URL, *url.URL) {
	c.t.Helper()
	var con protocolo.URLDeConexao
	if err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaConectar), nil, &con); err != nil {
		c.t.Fatalf("conectar: %v", err)
	}
	tela, _ := url.Parse(con.URL)
	codigo := "codigo-" + uuid.NewString()
	c.olx.mu.Lock()
	c.olx.codigos[codigo] = email
	c.olx.nomes[email] = nome
	c.olx.mu.Unlock()
	return tela, c.voltar("code=" + codigo + "&state=" + url.QueryEscape(tela.Query().Get("state")))
}

func (c *cena) voltar(consulta string) *url.URL {
	c.t.Helper()
	cli := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cli.Get(c.publico.URL + "/integracao-olx/oauth/retorno?" + consulta)
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		c.t.Fatalf("retorno = %d, queria 302", resp.StatusCode)
	}
	u, _ := url.Parse(resp.Header.Get("Location"))
	return u
}

// conectada é a cena com o vendedor da loja conectado.
func conectada(t *testing.T) *cena {
	t.Helper()
	c := novaCena(t, nil)
	c.cadastrarApp()
	if _, volta := c.autorizar("loja@terranobre.com.br", "Terra Nobre Imóveis"); volta.Query().Get("conectado") != "1" {
		t.Fatalf("volta = %s", volta)
	}
	return c
}

// entregar faz o que a OLX faz: um POST no webhook.
func (c *cena) entregar(caminho, corpo string, cabecalhos map[string]string) int {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, c.publico.URL+"/integracao-olx"+caminho, strings.NewReader(corpo))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range cabecalhos {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// caminhoDe tira do endereço cadastrado na OLX o caminho depois da URL
// pública ("/chat/<segredo>").
func caminhoDe(t *testing.T, endereco string) string {
	t.Helper()
	p, ok := strings.CutPrefix(endereco, "https://painel.teste/integracao-olx")
	if !ok {
		t.Fatalf("endereço cadastrado fora da URL pública: %q", endereco)
	}
	return p
}
