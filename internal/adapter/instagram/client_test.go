package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// A conta do Instagram tem id de 17 dígitos: o teste usa um que um float64 não
// guarda inteiro.
const contaIG = "17841400123456789"

type pedido struct {
	Metodo, Caminho, Autorizacao string
	Consulta                     url.Values
	Corpo                        []byte
}

type metaFalsa struct {
	mu       sync.Mutex
	pedidos  []pedido
	responde func(p pedido) (int, string)
}

func (m *metaFalsa) servir(t *testing.T) *Cliente {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		p := pedido{Metodo: r.Method, Caminho: r.URL.Path, Autorizacao: r.Header.Get("Authorization"), Consulta: r.URL.Query(), Corpo: corpo}
		m.mu.Lock()
		m.pedidos = append(m.pedidos, p)
		m.mu.Unlock()
		st, resp := m.responde(p)
		w.WriteHeader(st)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return New(slog.New(slog.NewTextHandler(io.Discard, nil)), ComBase(srv.URL))
}

func (m *metaFalsa) ultimo(t *testing.T) pedido {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.pedidos) == 0 {
		t.Fatal("nenhum pedido chegou à Meta")
	}
	return m.pedidos[len(m.pedidos)-1]
}

func (p pedido) json(t *testing.T) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(p.Corpo, &v); err != nil {
		t.Fatalf("corpo não é JSON: %s", p.Corpo)
	}
	return v
}

func TestURLDeAutorizacaoLevaAppRetornoEscoposEEstado(t *testing.T) {
	c := New(nil)
	u, err := url.Parse(c.URLDeAutorizacao(conversation.AppInstagram{ID: "app-1"}, "https://painel/api/oauth/instagram/callback", "estado-1"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "www.instagram.com" || q.Get("client_id") != "app-1" || q.Get("redirect_uri") != "https://painel/api/oauth/instagram/callback" ||
		q.Get("response_type") != "code" || q.Get("state") != "estado-1" ||
		q.Get("scope") != "instagram_business_basic,instagram_business_manage_messages,instagram_business_manage_comments" {
		t.Errorf("URL de autorização = %s", u)
	}
}

func TestTrocarCodigoDevolveOTokenLongoEAContaInteira(t *testing.T) {
	for _, forma := range []string{
		`{"data":[{"access_token":"curto-1","user_id":17841400123456789,"permissions":"instagram_business_basic"}]}`,
		`{"access_token":"curto-1","user_id":"17841400123456789"}`,
	} {
		m := &metaFalsa{responde: func(p pedido) (int, string) {
			switch p.Caminho {
			case "/oauth/access_token":
				return 200, forma
			case "/access_token":
				return 200, `{"access_token":"longo-1","token_type":"bearer","expires_in":5183944}`
			}
			return 404, `{}`
		}}
		c := m.servir(t)
		antes := time.Now()
		tok, err := c.TrocarCodigo(context.Background(), conversation.AppInstagram{ID: "app-1", Segredo: "seg-1"}, "https://retorno", "cod-1")
		if err != nil {
			t.Fatalf("forma %s: %v", forma, err)
		}
		if tok.Token != "longo-1" || tok.ContaIG != contaIG || tok.ExpiraEm.Before(antes.Add(59*24*time.Hour)) {
			t.Errorf("forma %s: token = %+v", forma, tok)
		}
		troca, _ := url.ParseQuery(string(m.pedidos[0].Corpo))
		if m.pedidos[0].Metodo != http.MethodPost || troca.Get("client_id") != "app-1" || troca.Get("client_secret") != "seg-1" ||
			troca.Get("grant_type") != "authorization_code" || troca.Get("code") != "cod-1" || troca.Get("redirect_uri") != "https://retorno" {
			t.Errorf("troca do código = %+v", troca)
		}
		longo := m.pedidos[1].Consulta
		if longo.Get("grant_type") != "ig_exchange_token" || longo.Get("client_secret") != "seg-1" || longo.Get("access_token") != "curto-1" {
			t.Errorf("troca pelo longo = %v", longo)
		}
	}
}

func TestRenovarEContaDoToken(t *testing.T) {
	m := &metaFalsa{responde: func(p pedido) (int, string) {
		switch p.Caminho {
		case "/refresh_access_token":
			return 200, `{"access_token":"longo-2","expires_in":5184000}`
		case "/v25.0/me":
			return 200, `{"id":"app-scoped-9","user_id":17841400123456789,"username":"loja","name":"Loja"}`
		}
		return 404, `{}`
	}}
	c := m.servir(t)
	tok, err := c.RenovarToken(context.Background(), "longo-1")
	if err != nil || tok.Token != "longo-2" || m.ultimo(t).Consulta.Get("grant_type") != "ig_refresh_token" {
		t.Errorf("renovar = %+v, %v", tok, err)
	}
	conta, err := c.ContaDoToken(context.Background(), "longo-2")
	if err != nil || conta.ID != contaIG || conta.Usuario != "loja" {
		t.Errorf("conta = %+v, %v; o id precisa ser o user_id inteiro, não o id do app", conta, err)
	}
	if p := m.ultimo(t); p.Autorizacao != "Bearer longo-2" || p.Consulta.Get("fields") != "user_id,username,name" {
		t.Errorf("pedido de /me = %+v", p)
	}
}

func TestInscricaoCaiParaOProximoConjuntoQuandoAMetaRecusaUmCampo(t *testing.T) {
	m := &metaFalsa{responde: func(p pedido) (int, string) {
		if strings.Contains(p.Consulta.Get("subscribed_fields"), "messaging_referral,") {
			return 400, `{"error":{"message":"Invalid field messaging_referral","code":100}}`
		}
		return 200, `{"success":true}`
	}}
	c := m.servir(t)
	if err := c.InscreverWebhooks(context.Background(), "longo-1"); err != nil {
		t.Fatal(err)
	}
	if got := m.ultimo(t).Consulta.Get("subscribed_fields"); got != "messages,messaging_postbacks,messaging_referrals,comments" {
		t.Errorf("inscrição ficou com %q", got)
	}

	// Token inválido não melhora com menos campos: para na primeira.
	m2 := &metaFalsa{responde: func(pedido) (int, string) {
		return 400, `{"error":{"message":"Error validating access token","type":"OAuthException","code":190}}`
	}}
	c2 := m2.servir(t)
	if err := c2.InscreverWebhooks(context.Background(), "velho"); !errors.Is(err, conversation.ErrCanalDesconectado) || len(m2.pedidos) != 1 {
		t.Errorf("token inválido = %v depois de %d pedidos", err, len(m2.pedidos))
	}
}

func TestEnvioPeloDirect(t *testing.T) {
	m := &metaFalsa{responde: func(pedido) (int, string) { return 200, `{"recipient_id":"igsid-1","message_id":"mid-1"}` }}
	c := m.servir(t)
	d := conversation.DestinoInstagram{Token: "longo-1", ContaIG: contaIG, Para: "igsid-1"}
	ctx := context.Background()

	id, err := c.EnviarTexto(ctx, d, "Olá!", false)
	p := m.ultimo(t)
	if err != nil || id != "mid-1" || p.Caminho != "/v25.0/"+contaIG+"/messages" || p.Autorizacao != "Bearer longo-1" {
		t.Fatalf("envio = %v %v %+v", id, err, p)
	}
	corpo := p.json(t)
	if corpo["recipient"].(map[string]any)["id"] != "igsid-1" || corpo["message"].(map[string]any)["text"] != "Olá!" ||
		corpo["messaging_type"] != nil || corpo["tag"] != nil {
		t.Errorf("corpo do envio automático = %v", corpo)
	}

	if _, err := c.EnviarTexto(ctx, d, "respondendo depois", true); err != nil {
		t.Fatal(err)
	}
	if corpo := m.ultimo(t).json(t); corpo["messaging_type"] != "MESSAGE_TAG" || corpo["tag"] != "HUMAN_AGENT" {
		t.Errorf("resposta humana sem a marca: %v", corpo)
	}

	antes := len(m.pedidos)
	if _, err := c.EnviarTexto(ctx, d, strings.Repeat("é", 501), false); err == nil || len(m.pedidos) != antes {
		t.Errorf("texto acima de 1000 bytes saiu: %v", err)
	}

	if _, err := c.EnviarMidia(ctx, d, conversation.MidiaImagem, "https://cdn/foto.jpg", false); err != nil {
		t.Fatal(err)
	}
	anexo := m.ultimo(t).json(t)["message"].(map[string]any)["attachment"].(map[string]any)
	if anexo["type"] != "image" || anexo["payload"].(map[string]any)["url"] != "https://cdn/foto.jpg" {
		t.Errorf("anexo = %v", anexo)
	}
	if _, err := c.EnviarMidia(ctx, d, conversation.TipoMidia("sticker"), "x", false); err == nil {
		t.Error("tipo de mídia desconhecido saiu")
	}

	if err := c.Digitando(ctx, d); err != nil {
		t.Fatal(err)
	}
	if corpo := m.ultimo(t).json(t); corpo["sender_action"] != "typing_on" || corpo["message"] != nil {
		t.Errorf("digitando = %v", corpo)
	}

	if _, err := c.ResponderComentario(ctx, "longo-1", contaIG, "coment-1", "Te chamei no Direct!"); err != nil {
		t.Fatal(err)
	}
	if corpo := m.ultimo(t).json(t); corpo["recipient"].(map[string]any)["comment_id"] != "coment-1" || corpo["recipient"].(map[string]any)["id"] != nil {
		t.Errorf("resposta privada = %v", corpo)
	}
}

func TestLinkDaPublicacao(t *testing.T) {
	m := &metaFalsa{responde: func(pedido) (int, string) {
		return 200, `{"permalink":"https://www.instagram.com/p/XYZ/","id":"midia-1"}`
	}}
	link, err := m.servir(t).LinkDaPublicacao(context.Background(), "longo-1", "midia-1")
	if p := m.ultimo(t); err != nil || link != "https://www.instagram.com/p/XYZ/" || p.Caminho != "/v25.0/midia-1" || p.Consulta.Get("fields") != "permalink" || p.Autorizacao != "Bearer longo-1" {
		t.Errorf("link = %q, %v; pedido %+v", link, err, p)
	}
}

func TestErrosDaMetaViramErrosDoDominio(t *testing.T) {
	casos := []struct {
		nome, resposta string
		status         int
		queria         error
	}{
		{"token vencido", `{"error":{"message":"Session has expired","type":"OAuthException","code":190}}`, 400, conversation.ErrCanalDesconectado},
		{"fora da janela", `{"error":{"message":"This message is sent outside of allowed window.","code":10,"error_subcode":2534022}}`, 400, conversation.ErrForaDaJanela},
		{"limite", `{"error":{"message":"Calls to this api have exceeded the rate limit.","code":613}}`, 400, conversation.ErrLimiteDeEnvio},
	}
	for _, c := range casos {
		m := &metaFalsa{responde: func(pedido) (int, string) { return c.status, c.resposta }}
		cli := m.servir(t)
		_, err := cli.EnviarTexto(context.Background(), conversation.DestinoInstagram{Token: "t", ContaIG: contaIG, Para: "p"}, "oi", false)
		if !errors.Is(err, c.queria) {
			t.Errorf("%s = %v; queria %v", c.nome, err, c.queria)
		}
	}
	m := &metaFalsa{responde: func(pedido) (int, string) {
		return 400, `{"error":{"message":"(#100) Param recipient is invalid","code":100}}`
	}}
	if _, err := m.servir(t).EnviarTexto(context.Background(), conversation.DestinoInstagram{Token: "t", ContaIG: contaIG, Para: "p"}, "oi", false); err == nil || !strings.Contains(err.Error(), "Param recipient is invalid") {
		t.Errorf("erro genérico perdeu a frase da Meta: %v", err)
	}
}

func TestWebhookViraEventos(t *testing.T) {
	corpo := `{"object":"instagram","entry":[{"id":"17841400123456789","time":1569262486134,"messaging":[
		{"sender":{"id":"igsid-1"},"recipient":{"id":"17841400123456789"},"timestamp":1700000000000,
		 "message":{"mid":"mid-texto","text":"quero saber o preço","referral":{"ref":"promo","ad_id":"120212","source":"ADS","type":"OPEN_THREAD","ads_context_data":{"ad_title":"Colchão em oferta"}}}},
		{"sender":{"id":"17841400123456789"},"recipient":{"id":"igsid-1"},"timestamp":1700000001000,
		 "message":{"mid":"mid-eco","text":"respondi pelo celular","is_echo":true}},
		{"sender":{"id":"igsid-2"},"recipient":{"id":"17841400123456789"},"timestamp":1700000002000,
		 "message":{"mid":"mid-audio","attachments":[{"type":"audio","payload":{"url":"https://cdn/a.mp4"}}]}},
		{"sender":{"id":"igsid-2"},"recipient":{"id":"17841400123456789"},"timestamp":1700000003000,
		 "message":{"mid":"mid-story","text":"que lindo!","reply_to":{"story":{"url":"https://cdn/story","id":"s1"}}}},
		{"sender":{"id":"igsid-3"},"recipient":{"id":"17841400123456789"},"timestamp":1700000004000,
		 "message":{"mid":"mid-mencao","attachments":[{"type":"story_mention","payload":{"url":"https://cdn/mencao"}}]}},
		{"sender":{"id":"igsid-3"},"recipient":{"id":"17841400123456789"},"timestamp":1700000005000,
		 "postback":{"mid":"mid-botao","title":"Quero um orçamento","payload":"ORCAMENTO"}},
		{"sender":{"id":"igsid-4"},"recipient":{"id":"17841400123456789"},"timestamp":1700000006000,
		 "referral":{"ref":"link-bio","source":"SHORTLINK","type":"OPEN_THREAD"}},
		{"sender":{"id":"igsid-1"},"recipient":{"id":"17841400123456789"},"timestamp":1700000007000,
		 "message":{"mid":"mid-apagada","is_deleted":true}},
		{"sender":{"id":"igsid-1"},"recipient":{"id":"17841400123456789"},"timestamp":1700000008000,
		 "reaction":{"mid":"mid-texto","action":"react","reaction":"love"}}
	],"changes":[{"field":"comments","value":{"id":"coment-1","text":"quanto custa?","from":{"id":"igsid-5","username":"maria"},"media":{"id":"midia-9","media_product_type":"REELS"}}}]}]}`
	evs, err := New(nil).InterpretarWebhook([]byte(corpo))
	if err != nil {
		t.Fatal(err)
	}
	por := map[string]conversation.EventoInstagram{}
	for _, e := range evs {
		por[string(e.IDExterno)+string(e.Tipo)] = e
	}
	if len(evs) != 8 {
		t.Fatalf("eventos = %d, queria 8 (apagada e reação ficam de fora): %+v", len(evs), evs)
	}
	txt := por["mid-textomensagem"]
	if txt.ContaIG != contaIG || txt.De != "igsid-1" || txt.Texto != "quero saber o preço" || txt.Eco ||
		txt.Anuncio == nil || txt.Anuncio.ID != "120212" || txt.Anuncio.Titulo != "Colchão em oferta" || !txt.Em.Equal(time.UnixMilli(1700000000000)) {
		t.Errorf("texto com anúncio = %+v", txt)
	}
	if eco := por["mid-ecomensagem"]; !eco.Eco || eco.Para != "igsid-1" {
		t.Errorf("eco = %+v", eco)
	}
	if a := por["mid-audiomensagem"]; len(a.Anexos) != 1 || a.Anexos[0].Tipo != "audio" || a.Anexos[0].URL != "https://cdn/a.mp4" {
		t.Errorf("áudio = %+v", a)
	}
	if s := por["mid-storymensagem"]; !s.RespostaAStory || s.StoryURL != "https://cdn/story" {
		t.Errorf("resposta a story = %+v", s)
	}
	if m := por["mid-mencaomensagem"]; !m.MencaoEmStory {
		t.Errorf("menção = %+v", m)
	}
	if b := por["mid-botaomensagem"]; b.Texto != "Quero um orçamento" {
		t.Errorf("botão = %+v", b)
	}
	if r := por["referencia"]; r.De != "igsid-4" || r.Anuncio == nil || r.Anuncio.Ref != "link-bio" {
		t.Errorf("referência = %+v", r)
	}
	if c := por["coment-1comentario"]; c.De != "igsid-5" || c.Usuario != "maria" || c.Texto != "quanto custa?" || c.MidiaID != "midia-9" {
		t.Errorf("comentário = %+v", c)
	}
}
