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

// Escrita de plataforma: retenção, notificações e preferências.

// SetRetention grava a política de retenção da conta. Nulo = guardar para
// sempre.
func (s *Servidor) SetRetention(ctx context.Context, req gen.SetRetentionRequestObject) (gen.SetRetentionResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a política de retenção.")
	}

	var dias *int32
	if req.Body.RetentionDays != nil {
		v := i32(int(*req.Body.RetentionDays))
		dias = &v
	}
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		return dbv1.New(tx).SalvarRetencaoV1(ctx, dbv1.SalvarRetencaoV1Params{ID: req.AccountID, RetentionDays: dias})
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	r := gen.Retention{}
	if req.Body.RetentionDays != nil {
		v := gen.RetentionRetentionDays(*req.Body.RetentionDays)
		r.RetentionDays = &v
	}
	return gen.SetRetention200JSONResponse(r), nil
}

// MarkNotificationRead marca uma notificação como lida.
func (s *Servidor) MarkNotificationRead(ctx context.Context, req gen.MarkNotificationReadRequestObject) (gen.MarkNotificationReadResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var n dbv1.Notification
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		n, err = dbv1.New(tx).MarcarNotificacaoLidaV1(ctx, dbv1.MarcarNotificacaoLidaV1Params{
			ID: req.NotificationID, AccountID: pgUUID(req.AccountID),
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Notificação não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.MarkNotificationRead200JSONResponse(paraNotificacaoV1(n)), nil
}

// MarkAllNotificationsRead marca todas as não lidas (opcionalmente de uma
// categoria) como lidas.
func (s *Servidor) MarkAllNotificationsRead(ctx context.Context, req gen.MarkAllNotificationsReadRequestObject) (gen.MarkAllNotificationsReadResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	categoria, filtrar := "", false
	if req.Body != nil && req.Body.Category != nil && *req.Body.Category != "todos" {
		categoria, filtrar = string(*req.Body.Category), true
	}

	var marcadas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		marcadas, err = dbv1.New(tx).MarcarTodasLidasV1(ctx, dbv1.MarcarTodasLidasV1Params{
			AccountID: pgUUID(req.AccountID), FiltrarCategoria: filtrar, Category: categoria,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	restantes, _ := s.q().ContarNaoLidasV1(ctx, pgUUID(req.AccountID))
	return gen.MarkAllNotificationsRead200JSONResponse(gen.MarkAllReadResponse{
		Marked: int(marcadas), UnreadTotal: int(restantes),
	}), nil
}

// SetNotificationPref liga/desliga uma célula da matriz evento × canal para o
// usuário corrente.
func (s *Servidor) SetNotificationPref(ctx context.Context, req gen.SetNotificationPrefRequestObject) (gen.SetNotificationPrefResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe evento, canal e estado.")
	}

	// Alerta crítico no painel é forçado: não deixa desligar (espelha a leitura).
	critico := req.Body.Event == gen.NotificationEventWaDisconnected || req.Body.Event == gen.NotificationEventSyncFailure
	forcado := critico && req.Body.Channel == gen.NotificationChannelInApp
	habilitado := req.Body.Enabled || forcado

	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		return dbv1.New(tx).SalvarPrefV1(ctx, dbv1.SalvarPrefV1Params{
			AccountID: req.AccountID, UserID: claims.UserID,
			Event: string(req.Body.Event), Channel: string(req.Body.Channel), Enabled: habilitado,
		})
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetNotificationPref200JSONResponse(gen.NotificationPref{
		Event: req.Body.Event, Channel: req.Body.Channel, Enabled: habilitado, Forced: forcado,
	}), nil
}

// paraNotificacaoV1 mapeia a linha do schema v1 para o contrato.
func paraNotificacaoV1(n dbv1.Notification) gen.Notification {
	nt := gen.Notification{
		ID:        n.ID,
		Title:     n.Title,
		Category:  categoriaDoContrato(n.Category),
		Level:     nivelDoContrato(n.Level),
		Read:      n.Read,
		CreatedAt: quandoContrato(n.CreatedAt),
	}
	if n.Body != "" {
		b := n.Body
		nt.Body = &b
	}
	return nt
}
