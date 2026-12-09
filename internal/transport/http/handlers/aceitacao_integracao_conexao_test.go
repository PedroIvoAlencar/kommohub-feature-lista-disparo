package handlers

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo/contrato"
)

// O módulo de integrações pela pilha do painel: ligar na conta, cadastrar o
// app, conectar, e o espelho das contas conectadas que o serviço avisa.

func (s *suite) caminhoIntegracao(resto string) string {
	return "/accounts/" + s.ContaID.String() + "/integrations" + resto
}

func (s *suite) ligarMercadoLivre() {
	s.T.Helper()
	if st, corpo := s.fazerJSON(http.MethodPost, s.caminhoIntegracao("/mercadolivre"), nil); st != http.StatusOK {
		s.T.Fatalf("ligar = %d %s", st, corpo)
	}
}

func (s *suite) eventoDeConexao(id, status string) protocolo.Evento {
	s.T.Helper()
	var ev protocolo.Evento
	if err := json.Unmarshal(contrato.Fixture("evento_conexao"), &ev); err != nil {
		s.T.Fatal(err)
	}
	ev.ID = id
	ev.ContaID = s.ContaID
	ev.Conexao.Status = status
	if status == protocolo.ConexaoExpirada {
		ev.Conexao.Motivo = "O Mercado Livre não aceitou mais a autorização desta conta."
		ev.Conexao.Usuario, ev.Conexao.Nome = "", ""
	}
	return ev
}

func (s *suite) contasConectadas() []gen.IntegrationAccount {
	s.T.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, s.caminhoIntegracao("/mercadolivre/accounts"), nil)
	if st != http.StatusOK {
		s.T.Fatalf("listar contas = %d %s", st, corpo)
	}
	var out []gen.IntegrationAccount
	_ = json.Unmarshal(corpo, &out)
	return out
}

func TestIntegracoes_LigarConfigurarEConectar(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())

	st, corpo := s.fazerJSON(http.MethodGet, s.caminhoIntegracao(""), nil)
	var lista []gen.Integration
	_ = json.Unmarshal(corpo, &lista)
	// O catálogo traz também as nativas (a Máquina de Vendas); o serviço
	// configurado é o Mercado Livre.
	i := slices.IndexFunc(lista, func(i gen.Integration) bool { return i.Slug == "mercadolivre" })
	if st != http.StatusOK || i < 0 {
		t.Fatalf("catálogo = %d %s", st, corpo)
	}
	ml := lista[i]
	if ml.Slug != "mercadolivre" || ml.Name != "Mercado Livre" || !ml.Available || ml.Enabled ||
		!ml.Capabilities.Channel || !ml.Capabilities.Leads || !ml.Capabilities.Catalog {
		t.Errorf("Mercado Livre no catálogo = %+v", ml)
	}

	// Sob demanda: sem ligar na conta, nada de configurar.
	if st, corpo := s.fazerJSON(http.MethodGet, s.caminhoIntegracao("/mercadolivre/app"), nil); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "Adicione a integração Mercado Livre") {
		t.Fatalf("app antes de ligar = %d %s", st, corpo)
	}

	s.ligarMercadoLivre()

	// Sem o app, conectar explica o que falta — com a mensagem do serviço.
	if st, corpo := s.fazerJSON(http.MethodPost, s.caminhoIntegracao("/mercadolivre/connect"), nil); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "Cadastre o ID e a chave secreta") {
		t.Fatalf("conectar sem app = %d %s", st, corpo)
	}

	segredo := "segredo-do-app-que-nao-volta-123456"
	st, corpo = s.fazerJSON(http.MethodPut, s.caminhoIntegracao("/mercadolivre/app"),
		map[string]any{"client_id": "5821930476153", "client_secret": segredo})
	var app gen.IntegrationApp
	_ = json.Unmarshal(corpo, &app)
	if st != http.StatusOK || !app.Configured || app.ClientSecretHint == nil || strings.Contains(string(corpo), segredo) {
		t.Fatalf("gravar app = %d %s", st, corpo)
	}
	if !strings.Contains(app.NotificationsURL, s.ContaID.String()) {
		t.Errorf("a URL de notificações tem de ser desta conta: %q", app.NotificationsURL)
	}

	st, corpo = s.fazerJSON(http.MethodPost, s.caminhoIntegracao("/mercadolivre/connect"), nil)
	var con gen.IntegrationConnectURL
	_ = json.Unmarshal(corpo, &con)
	if st != http.StatusOK || !strings.HasPrefix(con.AuthorizeURL, "https://auth.mercadolivre.com.br/authorization") {
		t.Fatalf("conectar = %d %s", st, corpo)
	}

	// Tudo o que foi ao serviço foi assinado (o falso recusa o contrário) e
	// pela rota da conta certa.
	if n := len(s.Integracao.gravador.Em("/interno/contas/" + s.ContaID.String() + "/app")); n != 1 {
		t.Errorf("o app foi ao serviço %d vezes, queria 1 (a leitura antes de ligar não pode chegar lá)", n)
	}
}

func TestIntegracoes_SoAdminLigaERemove(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	mustExec(t, s.DB, `UPDATE account_members SET role='operator' WHERE account_id=$1`, s.ContaID)
	if st, corpo := s.fazerJSON(http.MethodPost, s.caminhoIntegracao("/mercadolivre"), nil); st != http.StatusForbidden {
		t.Fatalf("operador ligando = %d %s", st, corpo)
	}
	if st, _ := s.fazerJSON(http.MethodDelete, s.caminhoIntegracao("/mercadolivre"), nil); st != http.StatusForbidden {
		t.Fatalf("operador removendo = %d", st)
	}
}

func TestIntegracoes_EventoDeConexaoEspelhaANotificaEDeduplica(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())

	// Integração desligada: o evento é aceito (o serviço para de reentregar) e
	// nada fica.
	if st, corpo := s.entregarEvento(s.eventoDeConexao("conexao:123456789:conectada:1", protocolo.ConexaoConectada)); st != http.StatusOK {
		t.Fatalf("evento de conta sem a integração = %d %s", st, corpo)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM integracao_contas WHERE account_id=$1`, s.ContaID); n != 0 {
		t.Fatalf("evento de integração desligada gravou %d conta(s)", n)
	}

	s.ligarMercadoLivre()
	conectada := s.eventoDeConexao("conexao:123456789:conectada:2", protocolo.ConexaoConectada)
	for range 2 { // a reentrega é a mesma coisa
		if st, corpo := s.entregarEvento(conectada); st != http.StatusOK {
			t.Fatalf("evento de conexão = %d %s", st, corpo)
		}
	}
	contas := s.contasConectadas()
	if len(contas) != 1 {
		t.Fatalf("contas = %+v", contas)
	}
	c := contas[0]
	if c.Status != gen.IntegrationAccountStatusActive || c.Username != "TERRANOBRE_IMOVEIS" || c.ExternalID != "123456789" ||
		c.AiEnabled || c.AiPublicEnabled || c.LeadFromOrders || c.UseAsCatalog || c.SourceLabel != "Mercado Livre" {
		t.Errorf("conta conectada = %+v (os interruptores nascem desligados)", c)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM webhook_events WHERE account_id=$1 AND source='integracao' AND processed`, s.ContaID); n != 1 {
		t.Errorf("eventos processados = %d, queria 1", n)
	}

	// Expirou: o espelho muda, o apelido fica, e a equipe é avisada uma vez.
	if st, corpo := s.entregarEvento(s.eventoDeConexao("conexao:123456789:expirada:3", protocolo.ConexaoExpirada)); st != http.StatusOK {
		t.Fatalf("evento de expiração = %d %s", st, corpo)
	}
	c = s.contasConectadas()[0]
	if c.Status != gen.IntegrationAccountStatusExpired || c.Username != "TERRANOBRE_IMOVEIS" ||
		c.StatusReason == nil || !strings.Contains(*c.StatusReason, "não aceitou mais") {
		t.Errorf("conta expirada = %+v", c)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM notifications WHERE account_id=$1 AND category='integracao'`, s.ContaID); n != 1 {
		t.Errorf("notificações de integração = %d, queria 1", n)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM integracao_contas WHERE account_id=$1`, s.ContaID); n != 1 {
		t.Errorf("a expiração criou outra conta: %d", n)
	}
}

func TestIntegracoes_EventoSemAssinaturaOuInvalidoERecusado(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	s.ligarMercadoLivre()
	corpo, _ := json.Marshal(s.eventoDeConexao("conexao:1:conectada:1", protocolo.ConexaoConectada))
	if st, _ := s.entregarEventoCru(corpo, []byte("um-chute-qualquer-de-segredo-com-tamanho")); st != http.StatusUnauthorized {
		t.Errorf("assinatura errada = %d, queria 401", st)
	}
	ev := s.eventoDeConexao("conexao:1:conectada:2", protocolo.ConexaoConectada)
	ev.Conexao.Status = "meio-conectada"
	if st, corpo := s.entregarEvento(ev); st != http.StatusBadRequest {
		t.Errorf("evento inválido = %d %s, queria 400", st, corpo)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM integracao_contas WHERE account_id=$1`, s.ContaID); n != 0 {
		t.Errorf("evento recusado deixou %d conta(s)", n)
	}
}

func TestIntegracoes_RemoverApagaNoServicoEDesconecta(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	s.ligarMercadoLivre()
	if st, corpo := s.entregarEvento(s.eventoDeConexao("conexao:123456789:conectada:1", protocolo.ConexaoConectada)); st != http.StatusOK {
		t.Fatalf("evento = %d %s", st, corpo)
	}

	// Com o serviço fora do ar, remover recusa: desligar só no núcleo deixaria
	// os tokens da plataforma guardados sem dono.
	s.Integracao.derrubar()
	if st, corpo := s.fazerJSON(http.MethodDelete, s.caminhoIntegracao("/mercadolivre"), nil); st != http.StatusServiceUnavailable ||
		!strings.Contains(string(corpo), "não respondeu") {
		t.Fatalf("remover com o serviço fora = %d %s", st, corpo)
	}
	if n := contar(t, s.DB, `SELECT count(*) FROM integracoes_ativas WHERE account_id=$1`, s.ContaID); n != 1 {
		t.Fatalf("a integração saiu mesmo com o serviço fora do ar")
	}
	s.Integracao.mu.Lock()
	s.Integracao.foraDoAr = false
	s.Integracao.mu.Unlock()

	if st, corpo := s.fazerJSON(http.MethodDelete, s.caminhoIntegracao("/mercadolivre"), nil); st != http.StatusNoContent {
		t.Fatalf("remover = %d %s", st, corpo)
	}
	if len(s.Integracao.removidas) != 1 || s.Integracao.removidas[0] != s.ContaID.String() {
		t.Errorf("o serviço apagou = %v", s.Integracao.removidas)
	}
	if c := s.contasConectadas(); len(c) != 1 || c[0].Status != gen.IntegrationAccountStatusRevoked {
		t.Errorf("a conta conectada devia ficar como desconectada (para religar as conversas): %+v", c)
	}
	// Depois de remover, um evento atrasado do serviço não ressuscita nada.
	if st, _ := s.entregarEvento(s.eventoDeConexao("conexao:123456789:conectada:9", protocolo.ConexaoConectada)); st != http.StatusOK {
		t.Fatalf("evento atrasado = %d", st)
	}
	if c := s.contasConectadas(); c[0].Status != gen.IntegrationAccountStatusRevoked {
		t.Errorf("evento depois de remover reconectou a conta: %+v", c[0])
	}
}

func TestIntegracoes_AjustesDaContaConectada(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	s.ligarMercadoLivre()
	if st, _ := s.entregarEvento(s.eventoDeConexao("conexao:123456789:conectada:1", protocolo.ConexaoConectada)); st != http.StatusOK {
		t.Fatal("evento de conexão recusado")
	}
	id := s.contasConectadas()[0].ID
	caminho := s.caminhoIntegracao("/mercadolivre/accounts/" + id.String())

	funil, etapa := uuid.New(), uuid.New()
	mustExec(t, s.DB, `INSERT INTO pipelines (id, account_id, name) VALUES ($1,$2,'Vendas')`, funil, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO pipeline_stages (id, account_id, pipeline_id, name) VALUES ($1,$2,$3,'Venda Mercado Livre')`, etapa, s.ContaID, funil)

	// Etapa de outra conta não entra (lacuna 11: é pelo id, e o id tem dono).
	if st, corpo := s.fazerJSON(http.MethodPatch, caminho, map[string]any{"lead_stage_id": uuid.NewString()}); st != http.StatusBadRequest {
		t.Fatalf("etapa de outra conta = %d %s", st, corpo)
	}
	st, corpo := s.fazerJSON(http.MethodPatch, caminho, map[string]any{
		"ai_public_enabled": true, "lead_from_orders": true, "lead_stage_id": etapa.String(), "source_label": "Mercado Livre — Loja",
	})
	var c gen.IntegrationAccount
	_ = json.Unmarshal(corpo, &c)
	if st != http.StatusOK || !c.AiPublicEnabled || c.AiEnabled || !c.LeadFromOrders || c.LeadStageID == nil ||
		*c.LeadStageID != etapa || c.SourceLabel != "Mercado Livre — Loja" {
		t.Fatalf("ajuste = %d %s", st, corpo)
	}
	st, corpo = s.fazerJSON(http.MethodPatch, caminho, map[string]any{"clear_lead_stage": true})
	var limpa gen.IntegrationAccount
	_ = json.Unmarshal(corpo, &limpa)
	if st != http.StatusOK || limpa.LeadStageID != nil || !limpa.LeadFromOrders {
		t.Fatalf("limpar a etapa = %d %s", st, corpo)
	}

	// O catálogo próprio da conta vence: os anúncios não entram por cima dele.
	s.Creds.valores[credencial.TipoMCPProdutosURL] = "https://catalogo.cliente/mcp"
	if st, corpo := s.fazerJSON(http.MethodPatch, caminho, map[string]any{"use_as_catalog": true}); st != http.StatusConflict ||
		!strings.Contains(string(corpo), "catálogo de produtos próprio") {
		t.Fatalf("catálogo com MCP próprio = %d %s", st, corpo)
	}
}

func TestIntegracoes_ListaJuntaODiagnosticoDoServico(t *testing.T) {
	s := novaSuite(t, comIntegracao(), comHTTP())
	s.ligarMercadoLivre()
	if st, _ := s.entregarEvento(s.eventoDeConexao("conexao:123456789:conectada:1", protocolo.ConexaoConectada)); st != http.StatusOK {
		t.Fatal("evento de conexão recusado")
	}
	ultima := time.Now().Add(-3 * time.Minute).UTC().Truncate(time.Second)
	s.Integracao.mu.Lock()
	s.Integracao.conexoes = []protocolo.ConexaoDoServico{{ContaExterna: "123456789", UltimaNotificacaoEm: &ultima, Pendentes: 2, Falhas: 1}}
	s.Integracao.mu.Unlock()

	c := s.contasConectadas()[0]
	if c.LastNotificationAt == nil || !c.LastNotificationAt.Equal(ultima) || c.Pending == nil || *c.Pending != 2 || *c.Failures != 1 {
		t.Errorf("diagnóstico = %+v", c)
	}

	// Sem o serviço, a lista sai do espelho — só sem o diagnóstico.
	s.Integracao.derrubar()
	c = s.contasConectadas()[0]
	if c.Status != gen.IntegrationAccountStatusActive || c.Pending != nil {
		t.Errorf("lista com o serviço fora = %+v", c)
	}

	// Desconectar e sincronizar precisam do serviço e dizem isso.
	caminho := s.caminhoIntegracao("/mercadolivre/accounts/" + c.ID.String())
	if st, _ := s.fazerJSON(http.MethodPost, caminho+"/sync", nil); st != http.StatusServiceUnavailable {
		t.Errorf("sincronizar com o serviço fora = %d", st)
	}
	if st, _ := s.fazerJSON(http.MethodDelete, caminho, nil); st != http.StatusServiceUnavailable {
		t.Errorf("desconectar com o serviço fora = %d", st)
	}
}
