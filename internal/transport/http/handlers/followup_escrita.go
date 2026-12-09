package handlers

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Escrita de follow-ups: cadências, seus passos e as inscrições.

// CreateCadence cria uma cadência com seus passos.
func (s *Servidor) CreateCadence(ctx context.Context, req gen.CreateCadenceRequestObject) (gen.CreateCadenceResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o nome da cadência.")
	}

	var c dbv1.FollowupCadence
	var passos []dbv1.FollowupStep
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		c, err = q.CriarCadenciaV1(ctx, dbv1.CriarCadenciaV1Params{
			AccountID:         req.AccountID,
			Name:              req.Body.Name,
			Description:       deref(req.Body.Description),
			Active:            req.Body.Active == nil || *req.Body.Active,
			BusinessHoursOnly: req.Body.BusinessHoursOnly == nil || *req.Body.BusinessHoursOnly,
		})
		if err != nil {
			return err
		}
		if err := gravarPassos(ctx, q, c.ID, req.Body.Steps); err != nil {
			return err
		}
		passos, err = q.ListarPassosCadenciaV1(ctx, c.ID)
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateCadence201JSONResponse(paraCadencia(c, passos)), nil
}

// UpdateCadence edita a cadência (parcial). Se `steps` vier, substitui todos.
func (s *Servidor) UpdateCadence(ctx context.Context, req gen.UpdateCadenceRequestObject) (gen.UpdateCadenceResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que muda na cadência.")
	}

	var c dbv1.FollowupCadence
	var passos []dbv1.FollowupStep
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		c, err = q.AtualizarCadenciaV1(ctx, dbv1.AtualizarCadenciaV1Params{
			ID: req.CadenceID, AccountID: req.AccountID,
			Name: req.Body.Name, Description: req.Body.Description,
			Active: req.Body.Active, BusinessHoursOnly: req.Body.BusinessHoursOnly,
		})
		if err != nil {
			return err
		}
		// steps ausente = manter; presente (mesmo vazio) = substituir.
		if req.Body.Steps != nil {
			if err := q.ApagarPassosCadenciaV1(ctx, c.ID); err != nil {
				return err
			}
			if err := gravarPassos(ctx, q, c.ID, req.Body.Steps); err != nil {
				return err
			}
		}
		passos, err = q.ListarPassosCadenciaV1(ctx, c.ID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Cadência não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateCadence200JSONResponse(paraCadencia(c, passos)), nil
}

// DeleteCadence apaga a cadência, seus passos e suas inscrições.
func (s *Servidor) DeleteCadence(ctx context.Context, req gen.DeleteCadenceRequestObject) (gen.DeleteCadenceResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var linhas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		if err := q.ApagarPassosCadenciaV1(ctx, req.CadenceID); err != nil {
			return err
		}
		if err := q.ApagarEnrollmentsDaCadenciaV1(ctx, dbv1.ApagarEnrollmentsDaCadenciaV1Params{CadenceID: req.CadenceID, AccountID: req.AccountID}); err != nil {
			return err
		}
		var err error
		linhas, err = q.ExcluirCadenciaV1(ctx, dbv1.ExcluirCadenciaV1Params{ID: req.CadenceID, AccountID: req.AccountID})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Cadência não encontrada.")
	}
	return gen.DeleteCadence204Response{}, nil
}

// StopEnrollment encerra uma inscrição manualmente.
func (s *Servidor) StopEnrollment(ctx context.Context, req gen.StopEnrollmentRequestObject) (gen.StopEnrollmentResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	motivo := "manual"
	if req.Body != nil && req.Body.Reason != nil && *req.Body.Reason != "" {
		motivo = *req.Body.Reason
	}

	var e dbv1.FollowupEnrollment
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		e, err = dbv1.New(tx).PararEnrollmentV1(ctx, dbv1.PararEnrollmentV1Params{
			ID: req.EnrollmentID, AccountID: req.AccountID, StopReason: motivo,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Inscrição não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.StopEnrollment200JSONResponse(paraEnrollmentV1(e, "", "")), nil
}

// gravarPassos insere os passos de uma cadência na ordem informada.
func gravarPassos(ctx context.Context, q *dbv1.Queries, cadenciaID gen.CadenceID, passos []gen.CadenceStepInput) error {
	for i, p := range passos {
		ordem := i32(i)
		if p.Sort != 0 {
			ordem = i32(p.Sort)
		}
		// A unidade escolhida manda quando vem; sem ela, o campo em minutos
		// continua valendo, que é como todo cliente antigo escreve.
		espera := duracaoDeMinutos(p.WaitMinutes)
		if p.Espera != nil {
			espera = *p.Espera
		}
		if err := q.CriarPassoCadenciaV1(ctx, dbv1.CriarPassoCadenciaV1Params{
			CadenceID: cadenciaID,
			Sort:      ordem,
			// wait_label existe no schema desde a v1 e vinha vazio. É texto de
			// exibição, não dado: quem agenda é sempre wait_minutes.
			WaitLabel:       rotuloDuracao(espera),
			WaitMinutes:     i32(duracaoEmMinutos(espera)),
			MessageTemplate: p.MessageTemplate,
		}); err != nil {
			return err
		}
	}
	return nil
}
