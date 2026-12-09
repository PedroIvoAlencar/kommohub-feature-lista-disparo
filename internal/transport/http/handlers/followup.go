package handlers

import (
	"context"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Cadências de follow-up e suas inscrições.

// ListCadences lista as cadências, cada uma com seus passos.
func (s *Servidor) ListCadences(ctx context.Context, req gen.ListCadencesRequestObject) (gen.ListCadencesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	cadencias, err := s.q().ListarCadenciasV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.Cadence, 0, len(cadencias))
	for _, c := range cadencias {
		passos, _ := s.q().ListarPassosCadenciaV1(ctx, c.ID)
		itens = append(itens, paraCadencia(c, passos))
	}
	return gen.ListCadences200JSONResponse(gen.CadencePage{
		Items: itens, Total: int64(len(itens)), Page: 1, PerPage: len(itens), HasNext: false,
	}), nil
}

// GetCadence detalha uma cadência.
func (s *Servidor) GetCadence(ctx context.Context, req gen.GetCadenceRequestObject) (gen.GetCadenceResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	c, err := s.q().BuscarCadenciaV1(ctx, dbv1.BuscarCadenciaV1Params{ID: req.CadenceID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Cadência não encontrada.")
	}
	passos, _ := s.q().ListarPassosCadenciaV1(ctx, c.ID)
	return gen.GetCadence200JSONResponse(paraCadencia(c, passos)), nil
}

// ListEnrollments lista as inscrições da conta (todas as cadências).
func (s *Servidor) ListEnrollments(ctx context.Context, req gen.ListEnrollmentsRequestObject) (gen.ListEnrollmentsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	pag, err := s.enrollmentsPagina(ctx, req.AccountID, uuid.Nil, false)
	if err != nil {
		return nil, err
	}
	return gen.ListEnrollments200JSONResponse(pag), nil
}

// ListCadenceEnrollments lista as inscrições de uma cadência.
func (s *Servidor) ListCadenceEnrollments(ctx context.Context, req gen.ListCadenceEnrollmentsRequestObject) (gen.ListCadenceEnrollmentsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	pag, err := s.enrollmentsPagina(ctx, req.AccountID, req.CadenceID, true)
	if err != nil {
		return nil, err
	}
	return gen.ListCadenceEnrollments200JSONResponse(pag), nil
}

func (s *Servidor) enrollmentsPagina(ctx context.Context, contaID, cadenciaID uuid.UUID, filtrar bool) (gen.EnrollmentPage, error) {
	linhas, err := s.q().ListarEnrollmentsV1(ctx, dbv1.ListarEnrollmentsV1Params{
		AccountID:       contaID,
		FiltrarCadencia: filtrar,
		CadenceID:       cadenciaID,
	})
	if err != nil {
		return gen.EnrollmentPage{}, transport.Interno(err)
	}
	itens := make([]gen.Enrollment, 0, len(linhas))
	for _, e := range linhas {
		en := gen.Enrollment{
			ID:             e.ID,
			CadenceID:      e.CadenceID,
			ConversationID: uuidDe(e.ConversationID),
			NextStep:       int(e.NextStep),
			Status:         enrollmentStatusDoContrato(e.Status),
			CreatedAt:      quandoContrato(e.CreatedAt),
		}
		if e.NextRunAt.Valid {
			t := e.NextRunAt.Time
			en.NextRunAt = &t
		}
		if e.LeadLabel != "" {
			ll := e.LeadLabel
			en.LeadLabel = &ll
		} else if e.ConversaNome != nil && *e.ConversaNome != "" {
			en.LeadLabel = e.ConversaNome
		}
		if e.ConversaPhone != nil && *e.ConversaPhone != "" {
			en.Phone = e.ConversaPhone
		}
		if e.StopReason != "" {
			if r := enrollmentStopReasonDoContrato(e.StopReason); r != "" {
				en.StopReason = &r
			}
		}
		itens = append(itens, en)
	}
	return gen.EnrollmentPage{
		Items: itens, Total: int64(len(itens)), Page: 1, PerPage: len(itens), HasNext: false,
	}, nil
}

func paraCadencia(c dbv1.FollowupCadence, passos []dbv1.FollowupStep) gen.Cadence {
	cad := gen.Cadence{
		ID:                c.ID,
		Name:              c.Name,
		Active:            c.Active,
		StopOnReply:       c.StopOnReply,
		StopOnStage:       c.StopOnStage,
		StopOnOptout:      c.StopOnOptout,
		BusinessHoursOnly: c.BusinessHoursOnly,
		SentCount:         int64(c.SentCount),
		RepliedCount:      int64(c.RepliedCount),
		CreatedAt:         quandoContrato(c.CreatedAt),
		Steps:             []gen.CadenceStep{},
	}
	if c.Description != "" {
		d := c.Description
		cad.Description = &d
	}
	for _, p := range passos {
		// A espera volta na maior unidade que couber exata, para o painel mostrar
		// "3 dias" no lugar de 4320 — inclusive nos passos que já estavam gravados.
		espera := duracaoLegivelDeMinutos(int(p.WaitMinutes))
		cad.Steps = append(cad.Steps, gen.CadenceStep{
			ID:              p.ID,
			Sort:            int(p.Sort),
			WaitMinutes:     int(p.WaitMinutes),
			Espera:          &espera,
			MessageTemplate: p.MessageTemplate,
		})
	}
	return cad
}
