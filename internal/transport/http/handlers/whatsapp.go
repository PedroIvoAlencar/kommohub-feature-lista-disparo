package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// WhatsApp (uazapi) e uso. A leitura do estado e o uso vêm do espelho local; o
// pareamento e o corte de sessão em si dependem do adapter uazapi (fase 2).

// GetWhatsappStatus devolve o estado da conexão de WhatsApp da conta.
func (s *Servidor) GetWhatsappStatus(ctx context.Context, req gen.GetWhatsappStatusRequestObject) (gen.GetWhatsappStatusResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	inst, err := s.q().BuscarInstanciaWhatsappV1(ctx, req.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Sem instância ainda: desconectado, não é erro.
		return gen.GetWhatsappStatus200JSONResponse(gen.WhatsappConnection{Status: gen.Disconnected}), nil
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	provedor := gen.Uazapi
	conn := gen.WhatsappConnection{
		Status:   statusWhatsAppV1(inst.Status),
		Provider: &provedor,
	}
	if inst.Phone != "" {
		p := inst.Phone
		conn.Phone = &p
	}
	if inst.Name != "" {
		n := inst.Name
		conn.Instance = &n
	}
	if inst.ConnectedAt.Valid {
		t := inst.ConnectedAt.Time
		conn.ConnectedAt = &t
	}
	return gen.GetWhatsappStatus200JSONResponse(conn), nil
}

// GetUsage devolve o uso de IA da conta no período. O schema de produção só
// guarda os tokens acumulados por conversa: sem custo em centavos e sem quebra
// por modelo ou por dia (a v1 mostra traço nisso — lacunas 06/08). Devolvemos o
// que há, honesto, em vez de números inventados.
func (s *Servidor) GetUsage(ctx context.Context, req gen.GetUsageRequestObject) (gen.GetUsageResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	ate := time.Now()
	desde := ate.AddDate(0, 0, -30)
	tokens, _ := s.q().MetricasUsoV1(ctx, dbv1.MetricasUsoV1Params{
		AccountID: req.AccountID,
		Desde:     pgTimestamptz(desde),
		Ate:       pgTimestamptz(ate),
	})

	return gen.GetUsage200JSONResponse(gen.UsageResponse{
		From:           openapi_types.Date{Time: desde},
		To:             openapi_types.Date{Time: ate},
		TokensIn:       0,
		TokensOut:      tokens,
		SpentCents:     0,
		BudgetExceeded: false,
		ByDay:          []gen.UsageByDay{},
		ByModel:        []gen.UsageByModel{},
	}), nil
}

// statusWhatsAppV1 traduz o status do espelho para o contrato. Os vocabulários
// coincidem, mas a tradução com fallback impede um status novo no banco de
// virar um valor que o cliente não renderiza.
func statusWhatsAppV1(bruto string) gen.WhatsappStatus {
	switch bruto {
	case "connected":
		return gen.Connected
	case "waiting":
		return gen.Waiting
	default:
		return gen.Disconnected
	}
}
