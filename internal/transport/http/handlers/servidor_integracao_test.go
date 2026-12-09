package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo/contrato"
)

// segredoDeTesteIntegracao assina a conversa entre o núcleo da suíte e o
// serviço de integração falso — nos dois sentidos.
var segredoDeTesteIntegracao = []byte("segredo-de-teste-da-integracao-com-entropia-suficiente")

// integracaoFalsa fala o protocolo de um serviço de integração (o do Mercado
// Livre, pelo manifesto das fixtures). Toda rota exige a assinatura: se o
// núcleo esquecer de assinar, o teste quebra aqui.
type integracaoFalsa struct {
	URL      string
	gravador *gravadorDeChamadas

	mu         sync.Mutex
	foraDoAr   bool
	clientID   string
	segredo    string
	conexoes   []protocolo.ConexaoDoServico
	removidas  []string
	enviarResp func(protocolo.PedidoDeEnvio) (int, any)
	// catalogo é o MCP dos anúncios: sem ele, a rota do catálogo responde
	// que não há conta conectada.
	catalogo http.Handler
}

// tokenDoCatalogoDeTeste é o token que o serviço falso entrega com o endereço.
const tokenDoCatalogoDeTeste = "token-do-catalogo-dos-anuncios"

// servirCatalogo faz o serviço falso atender o MCP dos anúncios em /mcp/,
// repassando ao servidor MCP falso — como o serviço de verdade, o endereço
// que ele devolve é relativo, e quem o completa é o núcleo.
func (f *integracaoFalsa) servirCatalogo(t *testing.T, base string) {
	t.Helper()
	destino, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.catalogo = httputil.NewSingleHostReverseProxy(destino)
	f.mu.Unlock()
}

// pedidosDeCatalogo são os pedidos de endereço do catálogo que o núcleo fez.
func (f *integracaoFalsa) pedidosDeCatalogo(conta string) []protocolo.PedidoDeCatalogo {
	var out []protocolo.PedidoDeCatalogo
	for _, r := range f.gravador.Em(protocolo.Rota(protocolo.RotaCatalogo, conta)) {
		var p protocolo.PedidoDeCatalogo
		_ = json.Unmarshal(r.Corpo, &p)
		out = append(out, p)
	}
	return out
}

func (f *integracaoFalsa) derrubar() { f.mu.Lock(); f.foraDoAr = true; f.mu.Unlock() }

func servidorIntegracao(t *testing.T) *integracaoFalsa {
	t.Helper()
	f := &integracaoFalsa{gravador: &gravadorDeChamadas{}}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /interno/manifesto", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(contrato.Fixture("manifesto"))
	})
	mux.HandleFunc("GET /interno/contas/{conta}/app", func(w http.ResponseWriter, r *http.Request) {
		protocolo.EscreverJSON(w, http.StatusOK, f.app(r.PathValue("conta")))
	})
	mux.HandleFunc("PUT /interno/contas/{conta}/app", func(w http.ResponseWriter, r *http.Request) {
		var e protocolo.AppEntrada
		_ = protocolo.LerJSON(r, &e)
		f.mu.Lock()
		if e.Segredo == "" && f.segredo == "" {
			f.mu.Unlock()
			protocolo.EscreverErro(w, http.StatusBadRequest, protocolo.ErroInvalido, "Informe a chave secreta do app (client secret).")
			return
		}
		f.clientID = e.ClientID
		if e.Segredo != "" {
			f.segredo = e.Segredo
		}
		f.mu.Unlock()
		protocolo.EscreverJSON(w, http.StatusOK, f.app(r.PathValue("conta")))
	})
	mux.HandleFunc("POST /interno/contas/{conta}/conectar", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		configurado := f.clientID != "" && f.segredo != ""
		f.mu.Unlock()
		if !configurado {
			protocolo.EscreverErro(w, http.StatusConflict, protocolo.ErroNaoConfigurado,
				"Cadastre o ID e a chave secreta do app do Mercado Livre antes de conectar.")
			return
		}
		protocolo.EscreverJSON(w, http.StatusOK, protocolo.URLDeConexao{
			URL: "https://auth.mercadolivre.com.br/authorization?client_id=" + f.clientID + "&state=x",
		})
	})
	mux.HandleFunc("GET /interno/contas/{conta}/conexoes", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		protocolo.EscreverJSON(w, http.StatusOK, append([]protocolo.ConexaoDoServico{}, f.conexoes...))
	})
	mux.HandleFunc("DELETE /interno/contas/{conta}/conexoes/{externa}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /interno/contas/{conta}/conexoes/{externa}/sincronizar", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("DELETE /interno/contas/{conta}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.removidas = append(f.removidas, r.PathValue("conta"))
		f.clientID, f.segredo = "", ""
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /interno/contas/{conta}/enviar", func(w http.ResponseWriter, r *http.Request) {
		var p protocolo.PedidoDeEnvio
		_ = protocolo.LerJSON(r, &p)
		f.mu.Lock()
		resp := f.enviarResp
		f.mu.Unlock()
		if resp == nil {
			protocolo.EscreverJSON(w, http.StatusOK, protocolo.RespostaDeEnvio{IDExterno: "resposta-" + p.Thread.ID})
			return
		}
		st, corpo := resp(p)
		protocolo.EscreverJSON(w, st, corpo)
	})

	mux.HandleFunc("POST /interno/contas/{conta}/catalogo", func(w http.ResponseWriter, r *http.Request) {
		var p protocolo.PedidoDeCatalogo
		_ = protocolo.LerJSON(r, &p)
		f.mu.Lock()
		tem := f.catalogo != nil
		f.mu.Unlock()
		if !tem || len(p.ContasExternas) == 0 {
			protocolo.EscreverErro(w, http.StatusNotFound, protocolo.ErroNaoEncontrado, "Nenhuma das contas pedidas está conectada.")
			return
		}
		protocolo.EscreverJSON(w, http.StatusOK, protocolo.URLDoCatalogo{
			URL: "/mcp/" + r.PathValue("conta") + "/" + strings.Join(p.ContasExternas, ","), Token: tokenDoCatalogoDeTeste,
		})
	})

	assinado := protocolo.ExigirAssinatura(segredoDeTesteIntegracao, mux)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		caido, catalogo := f.foraDoAr, f.catalogo
		f.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/mcp/") && catalogo != nil && !caido {
			// O MCP não é assinado: a autorização é o token do endereço.
			if r.Header.Get("Authorization") != "Bearer "+tokenDoCatalogoDeTeste {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			catalogo.ServeHTTP(w, r)
			return
		}
		corpo, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(corpo))
		f.gravador.registrar(r, corpo)
		if caido {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		assinado.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *integracaoFalsa) app(conta string) protocolo.App {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := protocolo.App{
		Configurado:       f.clientID != "" && f.segredo != "",
		ClientID:          f.clientID,
		URLDeRetorno:      "https://painel.teste/integracao-mercadolivre/oauth/retorno",
		URLDeNotificacoes: "https://painel.teste/integracao-mercadolivre/notificacoes/" + conta,
	}
	if len(f.segredo) > 4 {
		a.SegredoDica = "••••" + f.segredo[len(f.segredo)-4:]
	}
	return a
}

// entregarEvento faz o que o serviço faz: assina e entrega um evento no
// núcleo da suíte, pela pilha HTTP de produção.
func (s *suite) entregarEvento(ev protocolo.Evento) (int, []byte) {
	s.T.Helper()
	corpo, err := json.Marshal(ev)
	if err != nil {
		s.T.Fatal(err)
	}
	return s.entregarEventoCru(corpo, segredoDeTesteIntegracao)
}

func (s *suite) entregarEventoCru(corpo, segredo []byte) (int, []byte) {
	s.T.Helper()
	caminho := protocolo.Rota(protocolo.RotaEventos, "mercadolivre")
	ts := time.Now().Unix()
	req, _ := http.NewRequest(http.MethodPost, s.HTTP.URL+caminho, bytes.NewReader(corpo))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(protocolo.CabecalhoTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(protocolo.CabecalhoAssinatura, protocolo.Assinar(segredo, http.MethodPost, caminho, ts, corpo))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.T.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}
