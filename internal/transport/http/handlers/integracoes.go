package handlers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// Módulo de integrações, lado do painel. Cada plataforma roda num serviço
// próprio; o núcleo guarda quem ligou o quê e o espelho das contas conectadas,
// e repassa ao serviço o que é dele (o app, a autorização, o diagnóstico). O
// painel só fala com o núcleo: é aqui que ficam a sessão, os papéis e o
// contrato.

// nomesDasIntegracoes é o nome de cada integração quando o serviço dela não
// responde — a página continua dizendo do que se trata.
var nomesDasIntegracoes = map[string]string{"mercadolivre": "Mercado Livre", "olx": "OLX"}

func nomeDaIntegracao(slug string, m protocolo.Manifesto) string {
	if m.Nome != "" {
		return m.Nome
	}
	if n, ok := nomesDasIntegracoes[slug]; ok {
		return n
	}
	return slug
}

// ---------------------------------------------------------------- manifestos

// cacheDeManifestos guarda o que cada serviço declara. O catálogo do painel e
// as regras do canal leem o manifesto o tempo todo; perguntar ao serviço a
// cada vez seria uma chamada de rede por mensagem.
type cacheDeManifestos struct {
	mu    sync.Mutex
	itens map[string]manifestoGuardado
}

type manifestoGuardado struct {
	m   protocolo.Manifesto
	ok  bool
	ate time.Time
}

// Um manifesto bom vale minutos (muda só no deploy do serviço); uma falha vale
// segundos, para o painel não martelar um serviço caído nem esperar muito
// depois que ele volta.
const (
	validadeDoManifesto      = 5 * time.Minute
	validadeDaFalhaManifesto = 30 * time.Second
)

// manifestoDe devolve o manifesto da integração e se o serviço respondeu.
func (s *Servidor) manifestoDe(ctx context.Context, slug string) (protocolo.Manifesto, bool) {
	c := &s.manifestos
	c.mu.Lock()
	if g, ok := c.itens[slug]; ok && time.Now().Before(g.ate) {
		c.mu.Unlock()
		return g.m, g.ok
	}
	c.mu.Unlock()

	srv, err := s.integracoes.Servico(slug)
	if err != nil {
		return protocolo.Manifesto{}, false
	}
	m, err := srv.Manifesto(ctx)
	g := manifestoGuardado{m: m, ok: err == nil, ate: time.Now().Add(validadeDoManifesto)}
	if err != nil {
		g.ate = time.Now().Add(validadeDaFalhaManifesto)
		s.log.WarnContext(ctx, "o serviço de integração não devolveu o manifesto", "integracao", slug, "err", err)
	}
	c.mu.Lock()
	if c.itens == nil {
		c.itens = map[string]manifestoGuardado{}
	}
	c.itens[slug] = g
	c.mu.Unlock()
	return g.m, g.ok
}

// ---------------------------------------------------------------- auxiliares

func (s *Servidor) servicoDaIntegracao(slug gen.IntegrationSlug) (integracao.Servico, error) {
	srv, err := s.integracoes.Servico(string(slug))
	if err != nil {
		return nil, transport.NotFound("Esta integração não está disponível nesta instalação.")
	}
	return srv, nil
}

// exigirIntegracaoLigada: configurar ou conectar só depois de ligar na conta —
// é o "adicionar sob demanda", e é o que faz o núcleo aceitar os eventos dela.
func (s *Servidor) exigirIntegracaoLigada(ctx context.Context, contaID uuid.UUID, slug gen.IntegrationSlug) error {
	ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: string(slug)})
	if err != nil {
		return transport.Interno(err)
	}
	if !ligada {
		m, _ := s.manifestoDe(ctx, string(slug))
		return transport.Conflict("integracao_desligada",
			"Adicione a integração "+nomeDaIntegracao(string(slug), m)+" nesta conta, em Integrações, antes de configurá-la.")
	}
	return nil
}

// erroDoServico traduz a resposta de um serviço de integração. A mensagem de
// recusa já vem escrita para o usuário e vai para a tela como está.
func erroDoServico(slug string, err error) error {
	if errors.Is(err, integracao.ErrIndisponivel) {
		return transport.Indisponivel("O serviço da integração "+nomeDaIntegracao(slug, protocolo.Manifesto{})+
			" não respondeu agora. Tente de novo em instantes.", err)
	}
	var e *protocolo.Erro
	if errors.As(err, &e) {
		switch e.Codigo {
		case protocolo.ErroNaoEncontrado:
			return transport.NotFound(e.Mensagem)
		case protocolo.ErroInvalido, protocolo.ErroTextoInvalido:
			return transport.BadRequest(e.Mensagem)
		default:
			return transport.Conflict(e.Codigo, e.Mensagem)
		}
	}
	return transport.Interno(err)
}

func statusDaIntegracaoConta(status string) gen.IntegrationAccountStatus {
	switch status {
	case protocolo.ConexaoExpirada:
		return gen.IntegrationAccountStatusExpired
	case protocolo.ConexaoDesconectada:
		return gen.IntegrationAccountStatusRevoked
	default:
		return gen.IntegrationAccountStatusActive
	}
}

func paraIntegrationAccount(c dbv1.IntegracaoConta) gen.IntegrationAccount {
	out := gen.IntegrationAccount{
		ID:              c.ID,
		ExternalID:      c.ExternoID,
		Username:        c.Usuario,
		Status:          statusDaIntegracaoConta(c.Status),
		AiEnabled:       c.IaAtiva,
		AiPublicEnabled: c.IaEmPublico,
		SourceLabel:     c.Fonte,
		LeadFromOrders:  c.LeadPorPedido,
		UseAsCatalog:    c.Catalogo,
		ConnectedAt:     c.ConectadaEm.Time,
	}
	if c.Nome != "" {
		out.Name = &c.Nome
	}
	// Conectada com motivo é a plataforma recusando parte do que a conta usa
	// (um webhook da OLX); fora de conectada, é por que caiu.
	if c.MotivoStatus != "" {
		out.StatusReason = &c.MotivoStatus
	}
	if c.EtapaDoPedido.Valid {
		id := uuid.UUID(c.EtapaDoPedido.Bytes)
		out.LeadStageID = &id
	}
	return out
}

func (s *Servidor) publicarIntegracao(ctx context.Context, contaID uuid.UUID) {
	if s.eventos == nil {
		return
	}
	dados := map[string]any{"type": sse.EventoIntegracaoAtualizada, "at": time.Now().UTC()}
	if err := s.eventos.Publicar(ctx, contaID.String(), sse.EventoIntegracaoAtualizada, dados); err != nil {
		s.log.WarnContext(ctx, "não publiquei o evento de integração", "conta", contaID, "err", err)
	}
}

// ---------------------------------------------------------------- catálogo

// ListIntegrations: as integrações desta instalação e o estado na conta.
func (s *Servidor) ListIntegrations(ctx context.Context, req gen.ListIntegrationsRequestObject) (gen.ListIntegrationsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	out, err := s.integracoesDaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	return gen.ListIntegrations200JSONResponse(out), nil
}

func (s *Servidor) integracoesDaConta(ctx context.Context, contaID uuid.UUID) ([]gen.Integration, error) {
	ativas, err := s.q().IntegracoesAtivasV1(ctx, contaID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	ligada := map[string]time.Time{}
	for _, a := range ativas {
		ligada[a.Integracao] = a.AtivadaEm.Time
	}
	contagem, err := s.q().ContarIntegracaoContasConectadasV1(ctx, contaID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	conectadas := map[string]int{}
	for _, c := range contagem {
		conectadas[c.Integracao] = int(c.Conectadas)
	}

	out := []gen.Integration{}
	for _, slug := range s.integracoes.Slugs() {
		m, disponivel := s.manifestoDe(ctx, slug)
		i := gen.Integration{
			Slug:              gen.IntegrationSlug(slug),
			Name:              nomeDaIntegracao(slug, m),
			Description:       m.Descricao,
			Available:         disponivel,
			ConnectedAccounts: conectadas[slug],
			Capabilities: gen.IntegrationCapabilities{
				Channel: m.Capacidades.Canal != nil,
				Leads:   m.Capacidades.Leads,
				Catalog: m.Capacidades.Catalogo,
			},
		}
		if em, ok := ligada[slug]; ok {
			i.Enabled = true
			i.EnabledAt = &em
		}
		out = append(out, i)
	}
	// O Hermes não é serviço: aparece quando a instalação o tem.
	if s.hermesNaInstalacao() {
		out = append(out, integracaoHermes(ligada))
	}
	// A Máquina de Vendas é do próprio núcleo: toda instalação tem.
	out = append(out, integracaoMaquina(ligada))
	return out, nil
}

// EnableIntegration liga a integração na conta. Só admin: é ela que decide
// que conversas e leads de outra plataforma entram nesta conta.
func (s *Servidor) EnableIntegration(ctx context.Context, req gen.EnableIntegrationRequestObject) (gen.EnableIntegrationResponseObject, error) {
	claims, err := s.exigirAdminDaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	switch string(req.Integration) {
	case slugHermes:
		if !s.hermesNaInstalacao() {
			return nil, transport.NotFound("Esta integração não está disponível nesta instalação.")
		}
	case slugMaquina:
		// Nativa e de toda instalação: não há serviço a consultar.
	default:
		if _, err := s.servicoDaIntegracao(req.Integration); err != nil {
			return nil, err
		}
	}
	if err := s.q().AtivarIntegracaoV1(ctx, dbv1.AtivarIntegracaoV1Params{
		AccountID: req.AccountID, Integracao: string(req.Integration),
		AtivadaPor: pgtype.UUID{Bytes: claims.UserID, Valid: true},
	}); err != nil {
		return nil, transport.Interno(err)
	}
	if string(req.Integration) == slugHermes && s.geradorHermes != nil {
		// Ligou, já tem chave: a conta não cola nada. Falhou, a primeira
		// conversa tenta de novo (chaveHermes) — ligar não depende disso.
		if _, err := s.gerarChaveHermes(ctx, req.AccountID, false); err != nil {
			s.log.WarnContext(ctx, "Hermes ligado sem a chave gerada; a primeira conversa tenta de novo", "conta", req.AccountID, "err", err)
		}
	}
	if string(req.Integration) == slugMaquina {
		s.ligarMaquina(ctx, req.AccountID)
	}
	s.publicarIntegracao(ctx, req.AccountID)
	todas, err := s.integracoesDaConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	for _, i := range todas {
		if i.Slug == req.Integration {
			return gen.EnableIntegration200JSONResponse(i), nil
		}
	}
	return nil, transport.NotFound("Esta integração não está disponível nesta instalação.")
}

// DisableIntegration remove a integração da conta: o serviço apaga app e
// tokens, as contas conectadas viram desconectadas e o núcleo para de aceitar
// os eventos. As conversas ficam — são histórico do atendimento.
func (s *Servidor) DisableIntegration(ctx context.Context, req gen.DisableIntegrationRequestObject) (gen.DisableIntegrationResponseObject, error) {
	if _, err := s.exigirAdminDaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if string(req.Integration) == slugHermes {
		return s.desligarHermes(ctx, req.AccountID)
	}
	if string(req.Integration) == slugMaquina {
		return s.desligarMaquina(ctx, req.AccountID)
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	// O serviço primeiro: se ele não responder, a integração continua ligada
	// e o usuário tenta de novo — desligar só no núcleo deixaria tokens da
	// plataforma guardados sem ninguém que os use nem os apague.
	if err := srv.Remover(ctx, req.AccountID); err != nil {
		return nil, erroDoServico(string(req.Integration), err)
	}
	if _, err := s.q().DesconectarIntegracaoContasV1(ctx, dbv1.DesconectarIntegracaoContasV1Params{
		AccountID: req.AccountID, Integracao: string(req.Integration),
		MotivoStatus: "A integração foi removida desta conta.",
	}); err != nil {
		return nil, transport.Interno(err)
	}
	if _, err := s.q().DesativarIntegracaoV1(ctx, dbv1.DesativarIntegracaoV1Params{
		AccountID: req.AccountID, Integracao: string(req.Integration),
	}); err != nil {
		return nil, transport.Interno(err)
	}
	s.publicarIntegracao(ctx, req.AccountID)
	return gen.DisableIntegration204Response{}, nil
}

// ---------------------------------------------------------------- app e conexão

func paraIntegrationApp(a protocolo.App) gen.IntegrationApp {
	out := gen.IntegrationApp{
		Configured:       a.Configurado,
		RedirectURI:      a.URLDeRetorno,
		NotificationsURL: a.URLDeNotificacoes,
	}
	if a.ClientID != "" {
		out.ClientID = &a.ClientID
	}
	if a.SegredoDica != "" {
		out.ClientSecretHint = &a.SegredoDica
	}
	return out
}

func (s *Servidor) GetIntegrationApp(ctx context.Context, req gen.GetIntegrationAppRequestObject) (gen.GetIntegrationAppResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	if err := s.exigirIntegracaoLigada(ctx, req.AccountID, req.Integration); err != nil {
		return nil, err
	}
	app, err := srv.App(ctx, req.AccountID)
	if err != nil {
		return nil, erroDoServico(string(req.Integration), err)
	}
	return gen.GetIntegrationApp200JSONResponse(paraIntegrationApp(app)), nil
}

func (s *Servidor) SetIntegrationApp(ctx context.Context, req gen.SetIntegrationAppRequestObject) (gen.SetIntegrationAppResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	if err := s.exigirIntegracaoLigada(ctx, req.AccountID, req.Integration); err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.ClientID) == "" {
		return nil, transport.BadRequest("Informe o ID do app (client id), que aparece na página do app no painel de desenvolvedor da plataforma.")
	}
	app, err := srv.DefinirApp(ctx, req.AccountID, protocolo.AppEntrada{
		ClientID: strings.TrimSpace(req.Body.ClientID),
		Segredo:  strings.TrimSpace(deref(req.Body.ClientSecret)),
	})
	if err != nil {
		return nil, erroDoServico(string(req.Integration), err)
	}
	return gen.SetIntegrationApp200JSONResponse(paraIntegrationApp(app)), nil
}

func (s *Servidor) ConnectIntegration(ctx context.Context, req gen.ConnectIntegrationRequestObject) (gen.ConnectIntegrationResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	if err := s.exigirIntegracaoLigada(ctx, req.AccountID, req.Integration); err != nil {
		return nil, err
	}
	url, err := srv.URLDeConexao(ctx, req.AccountID)
	if err != nil {
		return nil, erroDoServico(string(req.Integration), err)
	}
	return gen.ConnectIntegration200JSONResponse{AuthorizeURL: url}, nil
}

// ---------------------------------------------------------------- contas conectadas

// ListIntegrationAccounts junta o espelho do núcleo (estado e interruptores)
// ao diagnóstico do serviço (última notificação, pendências). Sem o serviço,
// a lista sai mesmo assim — só sem o diagnóstico.
func (s *Servidor) ListIntegrationAccounts(ctx context.Context, req gen.ListIntegrationAccountsRequestObject) (gen.ListIntegrationAccountsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	contas, err := s.q().ListarIntegracaoContasV1(ctx, dbv1.ListarIntegracaoContasV1Params{
		AccountID: req.AccountID, Integracao: string(req.Integration),
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	diag := map[string]protocolo.ConexaoDoServico{}
	if len(contas) > 0 {
		if lista, err := srv.Conexoes(ctx, req.AccountID); err == nil {
			for _, d := range lista {
				diag[d.ContaExterna] = d
			}
		} else {
			s.log.WarnContext(ctx, "sem o diagnóstico das contas conectadas", "integracao", req.Integration, "err", err)
		}
	}
	out := make(gen.ListIntegrationAccounts200JSONResponse, 0, len(contas))
	for _, c := range contas {
		a := paraIntegrationAccount(c)
		if d, ok := diag[c.ExternoID]; ok {
			a.LastNotificationAt = d.UltimaNotificacaoEm
			p, f := d.Pendentes, d.Falhas
			a.Pending, a.Failures = &p, &f
			if c.Catalogo {
				n := d.ItensNoCatalogo
				a.CatalogItems, a.CatalogSyncedAt = &n, d.CatalogoSincronizadoEm
				if d.ErroDoCatalogo != "" {
					e := d.ErroDoCatalogo
					a.CatalogError = &e
				}
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func (s *Servidor) contaDaIntegracao(ctx context.Context, contaID uuid.UUID, slug gen.IntegrationSlug, id uuid.UUID) (dbv1.IntegracaoConta, error) {
	c, err := s.q().BuscarIntegracaoContaV1(ctx, dbv1.BuscarIntegracaoContaV1Params{
		ID: id, AccountID: contaID, Integracao: string(slug),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return c, transport.NotFound("Conta conectada não encontrada.")
	}
	if err != nil {
		return c, transport.Interno(err)
	}
	return c, nil
}

func (s *Servidor) UpdateIntegrationAccount(ctx context.Context, req gen.UpdateIntegrationAccountRequestObject) (gen.UpdateIntegrationAccountResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if _, err := s.servicoDaIntegracao(req.Integration); err != nil {
		return nil, err
	}
	// Integração removida da conta não se ajusta: religar depois traria de
	// volta interruptores (a IA respondendo em público) sem ninguém decidir.
	if err := s.exigirIntegracaoLigada(ctx, req.AccountID, req.Integration); err != nil {
		return nil, err
	}
	if _, err := s.contaDaIntegracao(ctx, req.AccountID, req.Integration, req.IntegrationAccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Envie o que deve mudar na conta conectada.")
	}
	b := req.Body
	params := dbv1.AjustarIntegracaoContaV1Params{
		ID: req.IntegrationAccountID, AccountID: req.AccountID, Integracao: string(req.Integration),
		IaAtiva: b.AiEnabled, IaEmPublico: b.AiPublicEnabled, LeadPorPedido: b.LeadFromOrders, Catalogo: b.UseAsCatalog,
	}
	if b.SourceLabel != nil {
		f := strings.TrimSpace(*b.SourceLabel)
		if f == "" {
			return nil, transport.BadRequest("Informe de onde vêm os leads desta conta — por exemplo, \"Mercado Livre\".")
		}
		params.Fonte = &f
	}
	switch {
	case b.ClearLeadStage != nil && *b.ClearLeadStage:
		params.MexeNaEtapa = true
	case b.LeadStageID != nil:
		// A etapa é guardada pelo id e tem de ser desta conta: um id de outra
		// conta faria o lead da venda cair num funil que não é deste cliente.
		if _, err := s.q().BuscarEtapaV1(ctx, dbv1.BuscarEtapaV1Params{ID: *b.LeadStageID, AccountID: req.AccountID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, transport.BadRequest("A etapa escolhida não existe nos funis desta conta. Escolha outra.")
			}
			return nil, transport.Interno(err)
		}
		params.MexeNaEtapa = true
		params.EtapaDoPedido = pgtype.UUID{Bytes: *b.LeadStageID, Valid: true}
	}
	if b.UseAsCatalog != nil && *b.UseAsCatalog {
		if err := s.catalogoProprioConfigurado(ctx, req.AccountID); err != nil {
			return nil, err
		}
	}
	c, err := s.q().AjustarIntegracaoContaV1(ctx, params)
	if err != nil {
		return nil, transport.Interno(err)
	}
	if b.UseAsCatalog != nil && *b.UseAsCatalog {
		// Pedir o endereço agora é o que faz o serviço começar a ler os
		// anúncios — sem isso, a primeira conversa encontraria o catálogo vazio.
		s.catalogoDaIntegracao(ctx, req.AccountID)
	}
	s.publicarIntegracao(ctx, req.AccountID)
	return gen.UpdateIntegrationAccount200JSONResponse(paraIntegrationAccount(c)), nil
}

// catalogoProprioConfigurado recusa usar os anúncios como catálogo quando a
// conta já tem o catálogo dela (MCP próprio): o agente consulta UM catálogo, e
// o que o cliente montou à mão vence. Juntar os dois é para depois.
func (s *Servidor) catalogoProprioConfigurado(ctx context.Context, contaID uuid.UUID) error {
	if s.credenciais == nil {
		return nil
	}
	_, err := s.credenciais.MCPProdutos(ctx, contaID)
	switch {
	case errors.Is(err, credencial.ErrNaoConfigurada):
		return nil
	case err != nil:
		return transport.Interno(err)
	default:
		return transport.Conflict("catalogo_proprio_configurado",
			"Esta conta já usa um catálogo de produtos próprio (Agente IA › Catálogo). Remova-o para usar os anúncios como catálogo.")
	}
}

func (s *Servidor) DisconnectIntegrationAccount(ctx context.Context, req gen.DisconnectIntegrationAccountRequestObject) (gen.DisconnectIntegrationAccountResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	c, err := s.contaDaIntegracao(ctx, req.AccountID, req.Integration, req.IntegrationAccountID)
	if err != nil {
		return nil, err
	}
	if err := srv.Desconectar(ctx, req.AccountID, c.ExternoID); err != nil && protocolo.CodigoDe(err) != protocolo.ErroNaoEncontrado {
		return nil, erroDoServico(string(req.Integration), err)
	}
	if _, err := s.q().GuardarIntegracaoContaV1(ctx, dbv1.GuardarIntegracaoContaV1Params{
		AccountID: req.AccountID, Integracao: string(req.Integration), ExternoID: c.ExternoID,
		Status: protocolo.ConexaoDesconectada, MotivoStatus: "Desconectada pelo painel.", Fonte: c.Fonte,
	}); err != nil {
		return nil, transport.Interno(err)
	}
	s.publicarIntegracao(ctx, req.AccountID)
	return gen.DisconnectIntegrationAccount204Response{}, nil
}

func (s *Servidor) SyncIntegrationAccount(ctx context.Context, req gen.SyncIntegrationAccountRequestObject) (gen.SyncIntegrationAccountResponseObject, error) {
	if _, err := s.autorizarEscritaNaConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	srv, err := s.servicoDaIntegracao(req.Integration)
	if err != nil {
		return nil, err
	}
	c, err := s.contaDaIntegracao(ctx, req.AccountID, req.Integration, req.IntegrationAccountID)
	if err != nil {
		return nil, err
	}
	if c.Status != protocolo.ConexaoConectada {
		return nil, transport.Conflict("conta_nao_conectada", "Esta conta não está conectada. Conecte de novo para buscar o que ficou para trás.")
	}
	if err := srv.Sincronizar(ctx, req.AccountID, c.ExternoID); err != nil {
		return nil, erroDoServico(string(req.Integration), err)
	}
	return gen.SyncIntegrationAccount202Response{}, nil
}
