package handlers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

const segredoDoAppDeTeste = "segredo-do-app-de-teste-1234"

func appInstagramNaAPI(t *testing.T, s *suite) gen.InstagramApp {
	t.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/instagram/app", nil)
	if st != http.StatusOK {
		t.Fatalf("GET app: %d — %s", st, corpo)
	}
	var app gen.InstagramApp
	_ = json.Unmarshal(corpo, &app)
	return app
}

func configurarAppInstagram(t *testing.T, s *suite) {
	t.Helper()
	if st, corpo := s.fazerJSON(http.MethodPut, "/accounts/"+s.ContaID.String()+"/instagram/app",
		map[string]any{"app_id": "app-de-teste", "app_secret": segredoDoAppDeTeste}); st != http.StatusOK {
		t.Fatalf("PUT app: %d — %s", st, corpo)
	}
}

// voltaDaMeta chama o callback como o navegador do cliente chamaria: sem o
// token do painel e sem seguir o redirecionamento. Devolve para onde ele manda.
func voltaDaMeta(t *testing.T, s *suite, consulta url.Values) *url.URL {
	t.Helper()
	cli := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cli.Get(s.HTTP.URL + "/oauth/instagram/callback?" + consulta.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("callback = %d; queria 302", resp.StatusCode)
	}
	destino, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return destino
}

func contasInstagramNaAPI(t *testing.T, s *suite) []gen.InstagramAccount {
	t.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/instagram/accounts", nil)
	if st != http.StatusOK {
		t.Fatalf("GET contas: %d — %s", st, corpo)
	}
	var out []gen.InstagramAccount
	_ = json.Unmarshal(corpo, &out)
	return out
}

// TestConectarInstagramPeloOAuth_Aceitacao: o cliente cola o app dele, a tela
// devolve o que colar na Meta, o botão leva à autorização, e a volta da Meta
// troca o código pelo token de 60 dias, lê a conta, liga os webhooks e grava
// tudo — com o state conferido, porque a rota é pública.
func TestConectarInstagramPeloOAuth_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	conta := s.ContaID.String()

	app := appInstagramNaAPI(t, s)
	if app.Configured || app.RedirectURI != "https://painel.teste/api/oauth/instagram/callback" ||
		app.WebhookURL != "https://painel.teste/api/webhooks/instagram/"+conta || len(app.VerifyToken) != 32 {
		t.Errorf("app antes de configurar = %+v", app)
	}
	if again := appInstagramNaAPI(t, s); again.VerifyToken != app.VerifyToken {
		t.Errorf("o token de verificação mudou entre duas leituras: %q, %q", app.VerifyToken, again.VerifyToken)
	}
	if st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/instagram/connect", nil); st != http.StatusConflict || !strings.Contains(string(corpo), "Cole o ID") {
		t.Errorf("conectar sem app = %d — %s", st, corpo)
	}
	if st, corpo := s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/instagram/app", map[string]any{"app_id": "app-de-teste"}); st != http.StatusBadRequest || !strings.Contains(string(corpo), "chave secreta") {
		t.Errorf("app sem segredo na primeira vez = %d — %s", st, corpo)
	}
	mustExec(t, s.DB, `UPDATE account_members SET role='viewer' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
	if st, _ := s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/instagram/app", map[string]any{"app_id": "x", "app_secret": "y"}); st != http.StatusForbidden {
		t.Errorf("quem só lê gravou o app: %d", st)
	}
	mustExec(t, s.DB, `UPDATE account_members SET role='admin' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)

	configurarAppInstagram(t, s)
	app = appInstagramNaAPI(t, s)
	if !app.Configured || app.AppID == nil || *app.AppID != "app-de-teste" || app.AppSecretHint == nil || strings.Contains(*app.AppSecretHint, segredoDoAppDeTeste) {
		t.Errorf("app configurado = %+v; o segredo só volta como dica", app)
	}
	// Omitir o segredo mantém o gravado.
	if st, corpo := s.fazerJSON(http.MethodPut, "/accounts/"+conta+"/instagram/app", map[string]any{"app_id": "app-de-teste"}); st != http.StatusOK {
		t.Errorf("trocar só o id = %d — %s", st, corpo)
	}

	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/instagram/connect", nil)
	if st != http.StatusOK {
		t.Fatalf("conectar: %d — %s", st, corpo)
	}
	var conexao gen.InstagramConnectURL
	_ = json.Unmarshal(corpo, &conexao)
	autorizar, _ := url.Parse(conexao.AuthorizeURL)
	estado := autorizar.Query().Get("state")
	if autorizar.Query().Get("client_id") != "app-de-teste" || autorizar.Query().Get("redirect_uri") != app.RedirectURI || estado == "" {
		t.Fatalf("URL de autorização = %s", conexao.AuthorizeURL)
	}

	destino := voltaDaMeta(t, s, url.Values{"code": {"codigo-bom"}, "state": {estado}})
	if destino.Host != "painel.teste" || destino.Path != "/configuracoes" || destino.Query().Get("instagram") != "conectado" || destino.Query().Get("secao") != "instagram" {
		t.Errorf("de volta ao painel em %s", destino)
	}
	contas := contasInstagramNaAPI(t, s)
	if len(contas) != 1 || contas[0].IgUserID != igDaLoja || contas[0].Username != "loja" || contas[0].Status != gen.InstagramAccountStatusActive ||
		contas[0].TokenExpiresAt == nil || contas[0].TokenExpiresAt.Before(time.Now().Add(59*24*time.Hour)) || !contas[0].AiEnabled {
		t.Fatalf("contas depois de conectar = %+v", contas)
	}
	var tokenRef string
	_ = s.DB.QueryRow(context.Background(), `SELECT token_ref FROM instagram_contas WHERE id=$1`, contas[0].ID).Scan(&tokenRef)
	if tokenRef != "longo-1" { // o abridor da suíte é a identidade: selado == claro
		t.Errorf("token gravado = %q; queria o longo, nunca o curto", tokenRef)
	}
	if insc := s.Instagram.UmaEm(t, "/v25.0/me/subscribed_apps"); insc.Token != "Bearer longo-1" || !strings.Contains(insc.Consulta, "messages") {
		t.Errorf("inscrição dos webhooks = %+v", insc)
	}
	troca := s.Instagram.UmaEm(t, "/oauth/access_token")
	if f, _ := url.ParseQuery(string(troca.Corpo)); f.Get("redirect_uri") != app.RedirectURI || f.Get("client_secret") != segredoDoAppDeTeste {
		t.Errorf("troca do código = %s", troca.Corpo)
	}

	// Conectar a mesma conta de novo reaproveita a linha.
	if d := voltaDaMeta(t, s, url.Values{"code": {"codigo-bom"}, "state": {estado}}); d.Query().Get("instagram") != "conectado" {
		t.Errorf("reconectar = %s", d)
	}
	if n := len(contasInstagramNaAPI(t, s)); n != 1 {
		t.Errorf("reconectar criou outra linha: %d contas", n)
	}

	antes := s.Instagram.Total()
	// O state válido com a conta trocada por outra, mantendo a assinatura: é
	// como alguém tentaria conectar o Instagram dele na conta de outro cliente.
	_, assinaturaValida, _ := strings.Cut(estado, ".")
	trocado := base64.RawURLEncoding.EncodeToString([]byte(uuid.NewString()+"|"+strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10))) + "." + assinaturaValida
	for nome, consulta := range map[string]url.Values{
		"assinado com outro segredo": {"code": {"codigo-bom"}, "state": {assinarEstado(s.ContaID, "segredo-errado", time.Now().Add(time.Minute))}},
		"com a conta trocada":        {"code": {"codigo-bom"}, "state": {trocado}},
		"vencido":                    {"code": {"codigo-bom"}, "state": {assinarEstado(s.ContaID, segredoDoAppDeTeste, time.Now().Add(-time.Minute))}},
		"sem state":                  {"code": {"codigo-bom"}},
		"adulterado":                 {"code": {"codigo-bom"}, "state": {estado + "0"}},
	} {
		if d := voltaDaMeta(t, s, consulta); d.Query().Get("instagram_erro") != "estado_invalido" {
			t.Errorf("state %s = %s; queria estado_invalido", nome, d)
		}
	}
	if s.Instagram.Total() != antes {
		t.Errorf("state inválido chegou a falar com a Meta: %s", s.Instagram.resumo())
	}
	if d := voltaDaMeta(t, s, url.Values{"state": {estado}, "error": {"access_denied"}, "error_description": {"The user denied your request."}}); d.Query().Get("instagram_erro") != "autorizacao_negada" {
		t.Errorf("autorização negada = %s", d)
	}
	if d := voltaDaMeta(t, s, url.Values{"code": {"codigo-velho"}, "state": {estado}}); d.Query().Get("instagram_erro") != "troca_falhou" {
		t.Errorf("código recusado = %s", d)
	}
}

// TestAjustarEDesconectarContaDoInstagram_Aceitacao: IA, origem e o aviso de
// atendimento automático por conta; o aviso não fica vazio; desconectar apaga
// o token e guarda a linha.
func TestAjustarEDesconectarContaDoInstagram_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comInstagram())
	conta := s.ContaID.String()
	id := contaDoInstagramDeTeste(t, s)
	caminho := "/accounts/" + conta + "/instagram/accounts/" + id.String()

	st, corpo := s.fazerJSON(http.MethodPatch, caminho, map[string]any{
		"ai_enabled": false, "source_label": "  Instagram da loja  ", "bot_disclosure": "Oi! Sou o robô da {{empresa}}.",
	})
	if st != http.StatusOK {
		t.Fatalf("ajustar: %d — %s", st, corpo)
	}
	var c gen.InstagramAccount
	_ = json.Unmarshal(corpo, &c)
	if c.AiEnabled || c.SourceLabel != "Instagram da loja" || c.BotDisclosure != "Oi! Sou o robô da {{empresa}}." {
		t.Errorf("ajustada = %+v", c)
	}
	if st, corpo := s.fazerJSON(http.MethodPatch, caminho, map[string]any{"bot_disclosure": "   "}); st != http.StatusBadRequest || !strings.Contains(string(corpo), "política da Meta") {
		t.Errorf("aviso vazio = %d — %s", st, corpo)
	}
	if st, _ := s.fazerJSON(http.MethodPatch, "/accounts/"+conta+"/instagram/accounts/"+uuid.NewString(), map[string]any{"ai_enabled": true}); st != http.StatusNotFound {
		t.Errorf("conta de fora = %d", st)
	}

	if st, corpo := s.fazerJSON(http.MethodDelete, caminho, nil); st != http.StatusNoContent {
		t.Fatalf("desconectar: %d — %s", st, corpo)
	}
	var status, token string
	_ = s.DB.QueryRow(context.Background(), `SELECT status, token_ref FROM instagram_contas WHERE id=$1`, id).Scan(&status, &token)
	if status != "desconectada" || token != "" {
		t.Errorf("desconectada = %s, token %q", status, token)
	}
	if contas := contasInstagramNaAPI(t, s); len(contas) != 1 || contas[0].Status != gen.InstagramAccountStatusRevoked {
		t.Errorf("a lista depois de desconectar = %+v", contas)
	}
}

// TestRenovacaoDoTokenDoInstagram_Aceitacao: o tick renova o token que já
// passou de 30 dias; deixa em paz o recente; expira — e avisa uma vez — a
// conta cujo token a Meta recusa ou que já venceu; e tenta de novo depois
// quando a falha é passageira e ainda há prazo.
func TestRenovacaoDoTokenDoInstagram_Aceitacao(t *testing.T) {
	s := novaSuite(t, comInstagram())
	ctx := context.Background()
	agora := time.Now()
	nova := func(ig, token string, renovadoHa time.Duration, venceEm time.Duration) uuid.UUID {
		var id uuid.UUID
		if err := s.DB.QueryRow(ctx, `INSERT INTO instagram_contas (account_id, ig_user_id, usuario, token_ref, token_renovado_em, token_expira_em)
			VALUES ($1,$2,$2,$3,$4,$5) RETURNING id`, s.ContaID, ig, token, agora.Add(-renovadoHa), agora.Add(venceEm)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	velha := nova("velha", "longo-a", 31*24*time.Hour, 29*24*time.Hour)
	recente := nova("recente", "longo-b", 5*24*time.Hour, 55*24*time.Hour)
	morta := nova("morta", "token-morto", 31*24*time.Hour, 29*24*time.Hour)
	instavel := nova("instavel", "token-instavel", 31*24*time.Hour, 29*24*time.Hour)
	vencida := nova("vencida", "token-instavel", 61*24*time.Hour, -time.Hour)

	renovados, expirados, err := s.Srv.RenovarTokensDoInstagram(ctx, agora)
	if err != nil || renovados != 1 || expirados != 2 {
		t.Fatalf("renovação = %d renovados, %d expirados, %v; queria 1 e 2", renovados, expirados, err)
	}
	estado := func(id uuid.UUID) (string, string) {
		var st, tok string
		_ = s.DB.QueryRow(ctx, `SELECT status, token_ref FROM instagram_contas WHERE id=$1`, id).Scan(&st, &tok)
		return st, tok
	}
	if st, tok := estado(velha); st != "conectada" || tok != "renovado-longo-a" {
		t.Errorf("a velha = %s %s; queria renovada", st, tok)
	}
	if st, tok := estado(recente); st != "conectada" || tok != "longo-b" {
		t.Errorf("a recente = %s %s; não era a hora", st, tok)
	}
	if st, _ := estado(morta); st != "expirada" {
		t.Errorf("a de token recusado = %s; queria expirada", st)
	}
	if st, tok := estado(instavel); st != "conectada" || tok != "token-instavel" {
		t.Errorf("a de falha passageira = %s %s; queria esperar a próxima volta", st, tok)
	}
	if st, _ := estado(vencida); st != "expirada" {
		t.Errorf("a vencida = %s; queria expirada", st)
	}

	// Dois ticks ao mesmo tempo podem pegar a mesma conta: quem avisa é só
	// quem de fato a passou para expirada.
	if n, err := s.Srv.q().ExpirarInstagramContaV1(ctx, morta); err != nil || n != 0 {
		t.Errorf("expirar de novo uma conta já expirada afetou %d linha(s): %v — a equipe seria avisada outra vez", n, err)
	}

	// A segunda volta não avisa de novo.
	if _, _, err := s.Srv.RenovarTokensDoInstagram(ctx, agora.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var avisos int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE account_id=$1 AND category='instagram'`, s.ContaID).Scan(&avisos)
	if avisos != 2 {
		t.Errorf("avisos à equipe = %d, queria 2 (um por conta expirada)", avisos)
	}
}
