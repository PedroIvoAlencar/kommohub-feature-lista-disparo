package olx

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A conexão do vendedor: OAuth, os três webhooks cadastrados na OLX com o
// segredo da conexão, e o que os webhooks entregam guardado na caixa.

func (c *cena) entregarFila() {
	c.t.Helper()
	for c.svc.entregarPendentes(context.Background(), "") > 0 {
	}
}

func (c *cena) conexoes() []protocolo.ConexaoDoServico {
	c.t.Helper()
	var out []protocolo.ConexaoDoServico
	if err := c.interno.Fazer(context.Background(), http.MethodGet, c.rota(protocolo.RotaConexoes), nil, &out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

func TestConectarCadastraOsTresWebhooks(t *testing.T) {
	c := novaCena(t, nil)
	app := c.cadastrarApp()
	if !app.Configurado || app.URLDeRetorno != "https://painel.teste/integracao-olx/oauth/retorno" || app.SegredoDica == "" {
		t.Errorf("app = %+v", app)
	}
	if strings.Contains(app.SegredoDica, "segredo-do-app") {
		t.Errorf("o segredo voltou inteiro na dica: %q", app.SegredoDica)
	}

	tela, volta := c.autorizar("Loja@TerraNobre.com.br", "Terra Nobre Imóveis")
	q := tela.Query()
	if !strings.HasPrefix(tela.String(), c.olx.URL+"/oauth?") || q.Get("response_type") != "code" || q.Get("client_id") != "kommohub-cliente-teste" ||
		q.Get("scope") != "basic_user_info chat autoservice autoupload" || q.Get("redirect_uri") != app.URLDeRetorno || len(q.Get("state")) < 32 {
		t.Errorf("tela da OLX = %s", tela)
	}
	if volta.String() != "https://painel.teste/integracoes?conectado=1&integracao=olx" {
		t.Fatalf("volta = %s", volta)
	}

	// Os três cadastros apontam para a MESMA conexão (o mesmo segredo), e o
	// lead e o aviso levam o token combinado.
	chat, leads, anuncios := c.olx.cadastrosDe("Loja@TerraNobre.com.br")
	if len(leads) != 1 || len(anuncios) != 1 || chat == "" {
		t.Fatalf("cadastros na OLX: chat %q, leads %v, anúncios %v", chat, leads, anuncios)
	}
	segredo := strings.TrimPrefix(caminhoDe(t, chat), "/chat/")
	if len(segredo) != 64 || caminhoDe(t, leads[0]["url"]) != "/leads/"+segredo || caminhoDe(t, anuncios[0]["url"]) != "/anuncios/"+segredo ||
		leads[0]["token"] == "" || leads[0]["token"] != anuncios[0]["token"] || anuncios[0]["method"] != "POST" {
		t.Errorf("chat %q, leads %v, anúncios %v", chat, leads, anuncios)
	}
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_olx.conexoes WHERE account_id=$1 AND segredo_hash=$2`, c.conta, hashDoSegredo(segredo)); n != 1 {
		t.Errorf("o segredo não está guardado como hash na conexão")
	}

	// O núcleo sabe da conta: o id é o hash do e-mail, o usuário é o e-mail.
	ev := c.nucleo.ultimo(t)
	if ev.Tipo != protocolo.EventoConexao || ev.ContaExterna != externoDoEmail("loja@terranobre.com.br") ||
		ev.Conexao.Status != protocolo.ConexaoConectada || ev.Conexao.Usuario != "Loja@TerraNobre.com.br" ||
		ev.Conexao.Nome != "Terra Nobre Imóveis" || ev.Conexao.Motivo != "" {
		t.Errorf("evento = %+v %+v", ev, ev.Conexao)
	}
	if strings.Contains(ev.ContaExterna, "@") {
		t.Errorf("o e-mail foi parar no id da conta: %q", ev.ContaExterna)
	}

	// O mesmo state não serve duas vezes.
	if v := c.voltar("code=x&state=" + q.Get("state")); v.Query().Get("erro") != "estado_invalido" {
		t.Errorf("state reusado = %s", v)
	}
}

func TestOQueOsWebhooksEntregamFicaNaCaixa(t *testing.T) {
	c := conectada(t)
	chat, leads, _ := c.olx.cadastrosDe("loja@terranobre.com.br")
	segredo := strings.TrimPrefix(caminhoDe(t, chat), "/chat/")
	token := leads[0]["token"]

	mensagem := `{"chatId":"c-1","message":"Ainda está disponível?","senderType":"account","email":"joao@email.com",` +
		`"name":"João","phone":"11999990000","messageTimestamp":"2026-10-16T10:00:00.000","messageId":"m-1","origin":"buyer","listId":"123"}`
	if st := c.entregar("/chat/"+segredo, mensagem, nil); st != http.StatusOK {
		t.Fatalf("chat = %d", st)
	}
	_ = c.entregar("/chat/"+segredo, mensagem, nil) // a mesma mensagem de novo
	lead := `{"source":"chat","listId":"123","name":"Maria","email":"maria@email.com","phone":"11988887777","externalId":"lead-9"}`
	for nome, caso := range map[string]struct {
		cabecalho map[string]string
		status    int
	}{
		"token puro":     {map[string]string{"Authorization": token}, http.StatusOK},
		"token Bearer":   {map[string]string{"Authorization": "Bearer " + token}, http.StatusOK},
		"sem cabeçalho":  {nil, http.StatusOK},
		"token errado":   {map[string]string{"Authorization": "outro-token"}, http.StatusUnauthorized},
		"segredo errado": {nil, http.StatusNotFound},
	} {
		caminho := "/leads/" + segredo
		if nome == "segredo errado" {
			caminho = "/leads/" + strings.Repeat("0", 64)
		}
		if st := c.entregar(caminho, lead, caso.cabecalho); st != caso.status {
			t.Errorf("lead com %s = %d, queria %d", nome, st, caso.status)
		}
	}
	if st := c.entregar("/anuncios/"+segredo, `{"id":"987","status":"REFUSED"}`, map[string]string{"Authorization": token}); st != http.StatusOK {
		t.Errorf("aviso de anúncio = %d", st)
	}

	// Uma linha por mensagem, lead e aviso — a reentrega não duplica.
	for tipo, queria := range map[string]int{"chat": 1, "lead": 1, "anuncio": 1} {
		if n := contar(t, c.pool, `SELECT count(*) FROM integracao_olx.entradas WHERE account_id=$1 AND tipo=$2`, c.conta, tipo); n != queria {
			t.Errorf("entradas de %s = %d, queria %d", tipo, n, queria)
		}
	}
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_olx.entradas WHERE account_id=$1 AND chave IN ('messageId:m-1','externalId:lead-9')`, c.conta); n != 2 {
		t.Errorf("chaves das entradas = %d", n)
	}
	d := c.conexoes()
	if len(d) != 1 || d[0].Pendentes != 3 || d[0].UltimaNotificacaoEm == nil || d[0].Usuario != "loja@terranobre.com.br" {
		t.Errorf("diagnóstico = %+v", d)
	}
}

func TestReconectarMantemAsURLsEOsCadastros(t *testing.T) {
	c := conectada(t)
	chat1, leads1, anuncios1 := c.olx.cadastrosDe("loja@terranobre.com.br")
	c.autorizar("loja@terranobre.com.br", "Terra Nobre Imóveis")
	chat2, leads2, anuncios2 := c.olx.cadastrosDe("loja@terranobre.com.br")
	if chat1 != chat2 || len(leads2) != 1 || len(anuncios2) != 1 || leads1[0]["url"] != leads2[0]["url"] || anuncios1[0]["url"] != anuncios2[0]["url"] {
		t.Errorf("reconectar mudou os cadastros: %q→%q, %v→%v, %v→%v", chat1, chat2, leads1, leads2, anuncios1, anuncios2)
	}
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_olx.conexoes WHERE account_id=$1`, c.conta); n != 1 {
		t.Errorf("conexões depois de reconectar = %d", n)
	}
}

func TestVendedorDeOutraContaNaoConecta(t *testing.T) {
	a := conectada(t)
	chat, _, _ := a.olx.cadastrosDe("loja@terranobre.com.br")

	b := novaCena(t, a.olx)
	b.cadastrarApp()
	if _, volta := b.autorizar("loja@terranobre.com.br", "Terra Nobre Imóveis"); volta.Query().Get("erro") != "vendedor_em_outra_conta" {
		t.Fatalf("volta da segunda conta = %s", volta)
	}
	if depois, _, _ := a.olx.cadastrosDe("loja@terranobre.com.br"); depois != chat {
		t.Errorf("a segunda conta trocou o chat da primeira: %q → %q", chat, depois)
	}
	if n := contar(t, b.pool, `SELECT count(*) FROM integracao_olx.conexoes WHERE account_id=$1`, b.conta); n != 0 {
		t.Errorf("a segunda conta guardou a conexão")
	}
}

func TestWebhookRecusadoViraMotivoESincronizarTentaDeNovo(t *testing.T) {
	c := novaCena(t, nil)
	c.olx.recusarAnuncios = true
	c.cadastrarApp()
	c.autorizar("loja@terranobre.com.br", "Terra Nobre Imóveis")
	ev := c.nucleo.ultimo(t)
	if ev.Conexao.Status != protocolo.ConexaoConectada || !strings.Contains(ev.Conexao.Motivo, "avisos de status dos anúncios") ||
		!strings.Contains(ev.Conexao.Motivo, "autoupload scope required") {
		t.Fatalf("evento = %+v", ev.Conexao)
	}
	if chat, leads, _ := c.olx.cadastrosDe("loja@terranobre.com.br"); chat == "" || len(leads) != 1 {
		t.Errorf("a recusa de um webhook derrubou os outros")
	}

	externa := externoDoEmail("loja@terranobre.com.br")
	err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaSincronizar, externa), nil, nil)
	if protocolo.CodigoDe(err) != protocolo.ErroNaoPermitido || !strings.Contains(err.Error(), "Conferir os webhooks na OLX") {
		t.Errorf("sincronizar com a recusa = %v", err)
	}

	c.olx.mu.Lock()
	c.olx.recusarAnuncios = false
	c.olx.mu.Unlock()
	if err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaSincronizar, externa), nil, nil); err != nil {
		t.Fatalf("sincronizar depois = %v", err)
	}
	c.entregarFila()
	if ev := c.nucleo.ultimo(t); ev.Conexao.Motivo != "" {
		t.Errorf("o motivo não saiu depois de ativar: %+v", ev.Conexao)
	}
	if _, leads, anuncios := c.olx.cadastrosDe("loja@terranobre.com.br"); len(leads) != 1 || len(anuncios) != 1 {
		t.Errorf("sincronizar duplicou ou não criou: %v %v", leads, anuncios)
	}
}

func TestDesconectarDesfazOsWebhooks(t *testing.T) {
	c := conectada(t)
	chat, _, _ := c.olx.cadastrosDe("loja@terranobre.com.br")
	externa := externoDoEmail("loja@terranobre.com.br")
	if err := c.interno.Fazer(context.Background(), http.MethodDelete, c.rota(protocolo.RotaConexao, externa), nil, nil); err != nil {
		t.Fatal(err)
	}
	if chat2, leads, anuncios := c.olx.cadastrosDe("loja@terranobre.com.br"); chat2 != "" || len(leads) != 0 || len(anuncios) != 0 {
		t.Errorf("sobrou na OLX: %q %v %v", chat2, leads, anuncios)
	}
	if st := c.entregar(caminhoDe(t, chat), `{"messageId":"m-2"}`, nil); st != http.StatusNotFound {
		t.Errorf("webhook de quem desconectou = %d", st)
	}
	if n := contar(t, c.pool, `SELECT count(*) FROM integracao_olx.conexoes WHERE account_id=$1 AND access IS NULL AND status='desconectada'`, c.conta); n != 1 {
		t.Errorf("o token ficou guardado depois de desconectar")
	}
}

func TestTokenRecusadoExpiraAConexao(t *testing.T) {
	c := conectada(t)
	chat, _, _ := c.olx.cadastrosDe("loja@terranobre.com.br")
	c.olx.revogarTudo()
	externa := externoDoEmail("loja@terranobre.com.br")
	err := c.interno.Fazer(context.Background(), http.MethodPost, c.rota(protocolo.RotaSincronizar, externa), nil, nil)
	if protocolo.CodigoDe(err) != protocolo.ErroDesconectada {
		t.Fatalf("sincronizar com o token recusado = %v", err)
	}
	c.entregarFila()
	if ev := c.nucleo.ultimo(t); ev.Conexao.Status != protocolo.ConexaoExpirada || ev.Conexao.Motivo == "" {
		t.Errorf("evento = %+v", ev.Conexao)
	}
	// Os webhooks continuam cadastrados na OLX: o que chegar fica guardado
	// para quando o vendedor reconectar.
	if st := c.entregar(caminhoDe(t, chat), `{"messageId":"m-3"}`, nil); st != http.StatusOK {
		t.Errorf("webhook de conexão expirada = %d", st)
	}
}

func TestRemoverAContaDesfazTudo(t *testing.T) {
	c := conectada(t)
	if err := c.interno.Fazer(context.Background(), http.MethodDelete, c.rota(protocolo.RotaConta), nil, nil); err != nil {
		t.Fatal(err)
	}
	if chat, leads, anuncios := c.olx.cadastrosDe("loja@terranobre.com.br"); chat != "" || len(leads) != 0 || len(anuncios) != 0 {
		t.Errorf("sobrou na OLX: %q %v %v", chat, leads, anuncios)
	}
	for _, tabela := range []string{"apps", "conexoes", "eventos_saida", "oauth_pendentes"} {
		if n := contar(t, c.pool, `SELECT count(*) FROM integracao_olx.`+tabela+` WHERE account_id=$1`, c.conta); n != 0 {
			t.Errorf("%s ficou com %d linhas", tabela, n)
		}
	}
}

func TestWebhookDeForaDosIPsDaOLX(t *testing.T) {
	c := novaCena(t, nil, func(cfg *Config) { cfg.IPsPermitidos = []string{"54.162.151.93"} })
	c.cadastrarApp()
	c.autorizar("loja@terranobre.com.br", "Terra Nobre Imóveis")
	chat, _, _ := c.olx.cadastrosDe("loja@terranobre.com.br")
	caminho := caminhoDe(t, chat)
	if st := c.entregar(caminho, `{"messageId":"m-1"}`, map[string]string{"X-Forwarded-For": "10.0.0.1, 54.162.151.93"}); st != http.StatusOK {
		t.Errorf("da OLX pelo proxy = %d", st)
	}
	// O primeiro endereço do X-Forwarded-For é de quem chamou: inventável.
	if st := c.entregar(caminho, `{"messageId":"m-2"}`, map[string]string{"X-Forwarded-For": "54.162.151.93, 10.0.0.1"}); st != http.StatusForbidden {
		t.Errorf("IP inventado = %d", st)
	}
}
