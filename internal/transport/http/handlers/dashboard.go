package handlers

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// GetOverview monta os números do dashboard a partir dos dados reais.
//
// O v1 mostra traço em alertas, leads quentes e custo de IA (lacuna 06/08).
// Aqui os números vêm das tabelas: conversas e mensagens do período, resumos e
// distribuição de auditoria, follow-ups enviados, e as notificações recentes
// como alertas.
func (s *Servidor) GetOverview(ctx context.Context, req gen.GetOverviewRequestObject) (gen.GetOverviewResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	dias := 7
	if req.Params.Days != nil && *req.Params.Days > 0 {
		dias = int(*req.Params.Days)
	}

	m, err := s.q().MetricasOverviewV1(ctx, dbv1.MetricasOverviewV1Params{
		AccountID: req.AccountID,
		Dias:      i32(dias),
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	// Alertas recentes = notificações de nível alerta/erro.
	notifs, _ := s.q().ListarNotificacoesV1(ctx, dbv1.ListarNotificacoesV1Params{AccountID: pgUUID(req.AccountID)})
	alertas := make([]gen.OverviewAlert, 0, 5)
	for _, n := range notifs {
		if n.Level != "alerta" && n.Level != "erro" {
			continue
		}
		al := gen.OverviewAlert{
			Level:     nivelDoContrato(n.Level),
			Title:     n.Title,
			CreatedAt: quandoContrato(n.CreatedAt),
		}
		alertas = append(alertas, al)
		if len(alertas) >= 5 {
			break
		}
	}

	hoje := time.Now()
	return gen.GetOverview200JSONResponse(gen.Overview{
		Days:          dias,
		From:          openapi_types.Date{Time: hoje.AddDate(0, 0, -dias)},
		To:            openapi_types.Date{Time: hoje},
		Conversations: int(m.Conversas),
		Messages:      int(m.Mensagens),
		AiReplies:     int(m.RespostasIa),
		Handoffs:      int(m.Handoffs),
		NewLeads:      int(m.Conversas),
		Summaries:     int(m.Resumos),
		AuditAlerts:   int(m.Alertas),
		AuditBreaches: int(m.Violacoes),
		FollowupsSent: int(m.FollowupsEnviados),
		CostCents:     0,
		HotLeads:      []gen.HotLead{},
		RecentAlerts:  alertas,
		Series:        []gen.OverviewPoint{},
	}), nil
}
