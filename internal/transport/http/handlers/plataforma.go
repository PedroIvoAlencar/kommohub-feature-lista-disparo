package handlers

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Notificações, preferências, configurações e uso.

// ListNotifications lista as notificações da conta, opcionalmente por categoria.
func (s *Servidor) ListNotifications(ctx context.Context, req gen.ListNotificationsRequestObject) (gen.ListNotificationsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	categoria, filtrar := "", false
	if req.Params.Category != nil && *req.Params.Category != "todos" {
		categoria, filtrar = string(*req.Params.Category), true
	}

	linhas, err := s.q().ListarNotificacoesV1(ctx, dbv1.ListarNotificacoesV1Params{
		AccountID:        pgUUID(req.AccountID),
		FiltrarCategoria: filtrar,
		Category:         categoria,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	naoLidas, _ := s.q().ContarNaoLidasV1(ctx, pgUUID(req.AccountID))

	itens := make([]gen.Notification, 0, len(linhas))
	for _, n := range linhas {
		itens = append(itens, paraNotificacaoV1(n))
	}
	nl := int(naoLidas)
	return gen.ListNotifications200JSONResponse(gen.NotificationPage{
		Items: itens, Total: int64(len(itens)), Page: 1, PerPage: len(itens), HasNext: false,
		UnreadTotal: nl,
	}), nil
}

// ListNotificationPrefs lista a matriz de preferências evento × canal.
//
// O v1 tem a tabela vazia; devolvemos a matriz padrão (tudo ligado, com os
// alertas críticos forçados no painel) para a tela poder renderizar.
func (s *Servidor) ListNotificationPrefs(ctx context.Context, req gen.ListNotificationPrefsRequestObject) (gen.ListNotificationPrefsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	guardadas, _ := s.q().ListarPrefsV1(ctx, req.AccountID)
	ligado := map[string]bool{}
	for _, p := range guardadas {
		ligado[p.Event+"::"+p.Channel] = p.Enabled
	}

	eventos := []gen.NotificationEvent{
		gen.NotificationEventWaDisconnected, gen.NotificationEventSyncFailure,
		gen.NotificationEventHandoff, gen.NotificationEventHotLead,
		gen.NotificationEventBudgetExceeded, gen.NotificationEventDailySummary,
	}
	canais := []gen.NotificationChannel{gen.NotificationChannelInApp, gen.NotificationChannelEmail, gen.NotificationChannelWhatsapp}

	var out []gen.NotificationPref
	for _, ev := range eventos {
		critico := ev == gen.NotificationEventWaDisconnected || ev == gen.NotificationEventSyncFailure
		for _, ch := range canais {
			// Alerta crítico é forçado no painel (in_app).
			forcado := critico && ch == gen.NotificationChannelInApp
			hab := true
			if v, ok := ligado[string(ev)+"::"+string(ch)]; ok {
				hab = v
			}
			if forcado {
				hab = true
			}
			out = append(out, gen.NotificationPref{Event: ev, Channel: ch, Enabled: hab, Forced: forcado})
		}
	}
	return gen.ListNotificationPrefs200JSONResponse(out), nil
}

// GetRetention devolve a política de retenção da conta.
func (s *Servidor) GetRetention(ctx context.Context, req gen.GetRetentionRequestObject) (gen.GetRetentionResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	dias, err := s.q().BuscarRetencaoV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	r := gen.Retention{}
	if dias != nil {
		v := gen.RetentionRetentionDays(*dias)
		r.RetentionDays = &v
	}
	return gen.GetRetention200JSONResponse(r), nil
}

// GetSettings devolve o estado das integrações da conta (sem os segredos).
func (s *Servidor) GetSettings(ctx context.Context, req gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	kinds, err := s.q().ListarCredsDaContaV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	tem := map[string]bool{}
	for _, k := range kinds {
		tem[k] = true
	}

	st := gen.AccountSettings{
		KommoConnected:   tem[string(credencial.TipoKommoToken)],
		OpenaiConfigured: tem[string(credencial.TipoOpenAIKey)],
		UazapiConfigured: tem[string(credencial.TipoUazapiURL)],
		OpenaiSource:     gen.CredentialSourceAccount,
		UazapiSource:     gen.CredentialSourceAccount,
		KommoStatus:      gen.KommoStatusNotConfigured,
	}
	if st.KommoConnected {
		st.KommoStatus = gen.KommoStatusOk
	}
	// A conta sem chave própria usa a da plataforma, quando esta instalação tem
	// uma. Dizer isso aqui é o que permite ao painel avisar "o agente não vai
	// responder" no caso em que NÃO há nenhuma das duas — que foi exatamente o
	// estado em que um cliente passou dias mudo sem ninguém saber por quê.
	if !st.OpenaiConfigured && s.chaveDaPlataforma != "" {
		st.OpenaiConfigured = true
		st.OpenaiSource = gen.CredentialSourceGlobal
	}
	instSet := tem[string(credencial.TipoUazapiInstance)]
	st.UazapiInstanceSet = &instSet

	// Catálogo de produtos externo (MCP). Ao painel vai só esquema+host: o
	// caminho da URL pode carregar chave, e segredo não volta ao navegador.
	mcpConfigurado := tem[string(credencial.TipoMCPProdutosURL)]
	st.McpProdutosConfigured = &mcpConfigurado
	if mcpConfigurado {
		if dados, err := s.credenciais.MCPProdutos(ctx, req.AccountID); err == nil {
			if u, err := url.Parse(dados.URL); err == nil && u.Host != "" {
				exibicao := u.Scheme + "://" + u.Host
				st.McpProdutosURL = &exibicao
			}
		}
	}
	// A consulta obrigatória mora no agente; conta sem agente fica sem o campo
	// (o padrão da coluna — ligada — vale quando a linha nascer).
	if agente, err := s.q().BuscarAgenteV1(ctx, req.AccountID); err == nil {
		st.McpProdutosConsultaObrigatoria = &agente.McpConsultaObrigatoria
		st.ResponderComAudio = &agente.ResponderComAudio
		if agente.VozElevenlabs != "" {
			st.ElevenlabsVoiceID = &agente.VozElevenlabs
		}
	}

	// A resposta em áudio segue o arranjo da OpenAI: chave da conta, senão a
	// da plataforma — e o painel precisa saber de qual das duas o áudio sai.
	elConfigurado, elOrigem := s.estadoDaChaveElevenLabs(ctx, req.AccountID)
	st.ElevenlabsConfigured = &elConfigurado
	st.ElevenlabsSource = elOrigem

	// A DeepSeek, no mesmo arranjo: o painel habilita os modelos dela só
	// quando há chave que resolva, e diz de quem é.
	ds := s.estadoDaChaveDeepSeek(ctx, req.AccountID)
	st.DeepseekConfigured = &ds.Configured
	st.DeepseekSource = ds.Source
	st.DeepseekHint = ds.Hint

	// As URLs de entrada que o cliente registra nos provedores. O endereço é o
	// mesmo desde a v1 (o domínio não mudou no corte), então valem para exibir e
	// copiar mesmo antes de reconectar. Vazias quando PUBLIC_API_URL não está no
	// processo — sem base pública não há URL honesta para mostrar.
	if u := s.urlWebhookWhatsApp(req.AccountID); u != "" {
		st.UazapiWebhookURL = &u
	}
	if u := s.urlWebhookKommo(req.AccountID); u != "" {
		st.KommoWebhookURL = &u
	}

	return gen.GetSettings200JSONResponse(st), nil
}

// urlWebhookKommo monta a URL de eventos do Kommo desta conta — o par do
// urlWebhookWhatsApp, mesma base pública.
func (s *Servidor) urlWebhookKommo(contaID uuid.UUID) string {
	if s.publicURL == "" {
		return ""
	}
	return strings.TrimRight(s.publicURL, "/") + "/webhooks/kommo/" + contaID.String()
}
