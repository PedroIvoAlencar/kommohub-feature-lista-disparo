package handlers

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversa"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Ações sobre uma conversa: pausar, retomar, assumir, liberar, reprocessar e
// inscrever numa cadência. Tudo escopo de conta, dentro de InTenantTx.

// PauseConversation pausa a IA na conversa.
func (s *Servidor) PauseConversation(ctx context.Context, req gen.PauseConversationRequestObject) (gen.PauseConversationResponseObject, error) {
	c, err := s.acaoConversa(ctx, req.AccountID, func(q *dbv1.Queries) (dbv1.Conversation, error) {
		return q.PausarConversaV1(ctx, dbv1.PausarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	})
	if err != nil {
		return nil, err
	}
	return gen.PauseConversation200JSONResponse(paraConversaV1(c)), nil
}

// ResumeConversation devolve a conversa para a IA responder.
func (s *Servidor) ResumeConversation(ctx context.Context, req gen.ResumeConversationRequestObject) (gen.ResumeConversationResponseObject, error) {
	c, err := s.acaoConversa(ctx, req.AccountID, func(q *dbv1.Queries) (dbv1.Conversation, error) {
		return q.RetomarConversaV1(ctx, dbv1.RetomarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	})
	if err != nil {
		return nil, err
	}
	return gen.ResumeConversation200JSONResponse(paraConversaV1(c)), nil
}

// TakeoverConversation faz um humano assumir o atendimento.
func (s *Servidor) TakeoverConversation(ctx context.Context, req gen.TakeoverConversationRequestObject) (gen.TakeoverConversationResponseObject, error) {
	c, err := s.acaoConversa(ctx, req.AccountID, func(q *dbv1.Queries) (dbv1.Conversation, error) {
		return q.AssumirConversaV1(ctx, dbv1.AssumirConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	})
	if err != nil {
		return nil, err
	}
	s.distribuirSeConfigurado(ctx, req.AccountID, c, "handoff")
	return gen.TakeoverConversation200JSONResponse(s.conversaComResponsavel(ctx, c)), nil
}

// ReleaseConversation devolve o atendimento para a IA.
func (s *Servidor) ReleaseConversation(ctx context.Context, req gen.ReleaseConversationRequestObject) (gen.ReleaseConversationResponseObject, error) {
	c, err := s.acaoConversa(ctx, req.AccountID, func(q *dbv1.Queries) (dbv1.Conversation, error) {
		return q.LiberarConversaV1(ctx, dbv1.LiberarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID})
	})
	if err != nil {
		return nil, err
	}
	return gen.ReleaseConversation200JSONResponse(paraConversaV1(c)), nil
}

// ReprocessConversation reprocessaria a última mensagem pela IA e aplicaria as
// ações no Kommo.
//
// O motor de IA e a escrita no Kommo ainda não estão ligados nesta fase; até lá
// a operação não inventa mudanças: responde "nada aplicado" em vez de fingir
// sucesso. Quando o worker existir, é aqui que o job é enfileirado.
func (s *Servidor) ReprocessConversation(ctx context.Context, req gen.ReprocessConversationRequestObject) (gen.ReprocessConversationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	// Confirma que a conversa existe e é da conta, para responder 404 correto.
	if _, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.ConversationID, AccountID: req.AccountID}); err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}
	return gen.ReprocessConversation200JSONResponse(gen.ReprocessResponse{
		Applied: 0,
		Changes: []gen.ReprocessChange{},
	}), nil
}

// EnrollConversation inscreve a conversa numa cadência de follow-up.
func (s *Servidor) EnrollConversation(ctx context.Context, req gen.EnrollConversationRequestObject) (gen.EnrollConversationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a conversa a inscrever.")
	}

	// A cadência e a conversa precisam ser da conta.
	if _, err := s.q().BuscarCadenciaV1(ctx, dbv1.BuscarCadenciaV1Params{ID: req.CadenceID, AccountID: req.AccountID}); err != nil {
		return nil, transport.NotFound("Cadência não encontrada.")
	}
	conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: req.Body.ConversationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Conversa não encontrada.")
	}

	var out dbv1.FollowupEnrollment
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		// Idempotência: se já houver inscrição ativa nesta cadência para a
		// conversa, devolve a existente em vez de duplicar.
		if e, err := q.BuscarEnrollmentAtivoV1(ctx, dbv1.BuscarEnrollmentAtivoV1Params{
			AccountID: req.AccountID, CadenceID: req.CadenceID, ConversationID: pgUUID(req.Body.ConversationID),
		}); err == nil {
			out = e
			return nil
		}
		params := dbv1.CriarEnrollmentV1Params{
			AccountID:      req.AccountID,
			CadenceID:      req.CadenceID,
			ConversationID: pgUUID(req.Body.ConversationID),
			LeadLabel:      conv.Name,
		}
		if req.Body.StartAt != nil {
			params.NextRunAt = pgtype.Timestamptz{Time: *req.Body.StartAt, Valid: true}
		}
		e, err := q.CriarEnrollmentV1(ctx, params)
		if err != nil {
			return err
		}
		out = e
		return nil
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.EnrollConversation201JSONResponse(paraEnrollmentV1(out, conv.Name, conv.Phone)), nil
}

// acaoConversa roda um UPDATE de estado dentro de InTenantTx e devolve a linha.
func (s *Servidor) acaoConversa(
	ctx context.Context, contaID gen.AccountID,
	fn func(*dbv1.Queries) (dbv1.Conversation, error),
) (dbv1.Conversation, error) {
	if _, err := s.autorizarConta(ctx, contaID); err != nil {
		return dbv1.Conversation{}, err
	}
	var c dbv1.Conversation
	err := postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		var err error
		c, err = fn(dbv1.New(tx))
		return err
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dbv1.Conversation{}, transport.NotFound("Conversa não encontrada.")
		}
		return dbv1.Conversation{}, transport.Interno(err)
	}
	return c, nil
}

// paraConversaV1 mapeia a linha do schema v1 para o contrato. Não preenche
// prévia/remetente da última mensagem: numa resposta de ação a tela recarrega a
// thread de qualquer forma.
func paraConversaV1(c dbv1.Conversation) gen.Conversation {
	out := gen.Conversation{
		ID:    c.ID,
		Name:  c.Name,
		Phone: c.Phone,
		// O status é DERIVADO das flags, não lido da coluna. Pausar grava só
		// `paused`; a coluna `status` continua "ia", e devolver esse valor fazia a
		// tela mostrar "IA" logo depois de o operador pausar — a ação parecia não
		// ter funcionado. A listagem já derivava (conversarepov1.go); a resposta
		// da ação, não, e é justamente ela que a tela usa para atualizar na hora.
		Status:    StatusConversaDoContrato(string(conversa.StatusDaConversa(c.Status, c.Paused, c.Human))),
		Paused:    c.Paused,
		Unread:    int(c.Unread),
		CreatedAt: quandoContrato(c.CreatedAt),
	}
	if c.Stage != "" {
		e := c.Stage
		out.StageLabel = &e
	}
	if c.Funnel != "" {
		f := c.Funnel
		out.PipelineLabel = &f
	}
	if c.LastMessageAt.Valid {
		t := c.LastMessageAt.Time
		out.LastMessageAt = &t
	}
	if c.ExternalLeadID != nil && *c.ExternalLeadID != 0 {
		id := strconv.FormatInt(*c.ExternalLeadID, 10)
		out.ExternalLeadID = &id
	}
	comCanal(&out, c.Canal, c.InstagramUsuario, c.InstagramFoto, c.AnuncioID, c.AnuncioTitulo, c.IntegracaoUsuario)
	return out
}

// paraEnrollmentV1 mapeia uma inscrição recém-criada para o contrato.
func paraEnrollmentV1(e dbv1.FollowupEnrollment, nome, telefone string) gen.Enrollment {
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
	rotulo := e.LeadLabel
	if rotulo == "" {
		rotulo = nome
	}
	if rotulo != "" {
		en.LeadLabel = &rotulo
	}
	if telefone != "" {
		en.Phone = &telefone
	}
	return en
}
