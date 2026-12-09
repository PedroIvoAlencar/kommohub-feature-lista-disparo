package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Resumos, auditoria e digest diário.

const resumosPorPagina = 20

// ListSummaries lista os resumos, paginados e opcionalmente por período.
func (s *Servidor) ListSummaries(ctx context.Context, req gen.ListSummariesRequestObject) (gen.ListSummariesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	pagina := 1
	if req.Params.Page != nil && *req.Params.Page > 0 {
		pagina = *req.Params.Page
	}
	desde, ate := intervaloOpcional(req.Params.From, req.Params.To)

	linhas, err := s.q().ListarResumosV1(ctx, dbv1.ListarResumosV1Params{
		AccountID:    req.AccountID,
		Desde:        desde,
		Ate:          ate,
		Lim:          i32(resumosPorPagina),
		Deslocamento: i32((pagina - 1) * resumosPorPagina),
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	total, _ := s.q().ContarResumosV1(ctx, dbv1.ContarResumosV1Params{
		AccountID: req.AccountID, Desde: desde, Ate: ate,
	})

	itens := make([]gen.Summary, 0, len(linhas))
	for _, r := range linhas {
		sm := gen.Summary{
			ID:             r.ID,
			ConversationID: uuidDe(r.ConversationID),
			Sentiment:      sentimentoDoContrato(r.Sentiment),
			AuditStatus:    auditStatusDoContrato(r.AuditStatus),
			CreatedAt:      quandoContrato(r.CreatedAt),
			Objections:     linhasNaoVazias(r.Objections),
			NextSteps:      linhasNaoVazias(r.NextSteps),
			AuditNotes:     linhasNaoVazias(r.AuditNotes),
		}
		if r.LeadLabel != "" {
			ll := r.LeadLabel
			sm.LeadLabel = &ll
		}
		if r.Intent != "" {
			it := r.Intent
			sm.Intent = &it
		}
		itens = append(itens, sm)
	}

	return gen.ListSummaries200JSONResponse(gen.SummaryPage{
		Items:   itens,
		Total:   total,
		Page:    pagina,
		PerPage: resumosPorPagina,
		HasNext: int64((pagina-1)*resumosPorPagina+len(itens)) < total,
	}), nil
}

// GetAuditGuidelines devolve a régua de auditoria da conta.
func (s *Servidor) GetAuditGuidelines(ctx context.Context, req gen.GetAuditGuidelinesRequestObject) (gen.GetAuditGuidelinesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	g, err := s.q().BuscarDiretrizesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.GetAuditGuidelines200JSONResponse(gen.AuditGuidelines{Guidelines: g}), nil
}

// GetDigestConfig devolve a configuração do resumo diário.
func (s *Servidor) GetDigestConfig(ctx context.Context, req gen.GetDigestConfigRequestObject) (gen.GetDigestConfigResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	c, err := s.q().BuscarDigestConfigV1(ctx, req.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Sem config ainda: o padrão desligado. Qualquer OUTRO erro precisa ser
		// erro de verdade — devolver o padrão num timeout de banco semearia o
		// formulário vazio e o próximo salvar apagaria a orientação gravada.
		return gen.GetDigestConfig200JSONResponse(gen.DigestConfig{Enabled: false, Hour: 19}), nil
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	cfg := gen.DigestConfig{
		Enabled: c.Enabled,
		Hour:    int(hhParaHora(c.Hour)),
	}
	if c.ReportInstruction != "" {
		ins := c.ReportInstruction
		cfg.Instruction = &ins
	}
	if c.LastReport != "" {
		lr := c.LastReport
		cfg.LastReport = &lr
	}
	if c.LastRunAt.Valid {
		t := c.LastRunAt.Time
		cfg.LastRunAt = &t
	}
	cfg.Sections = secoesDoDigest([]byte(c.ReportSections))
	return gen.GetDigestConfig200JSONResponse(cfg), nil
}

// ListDigestRecipients lista os destinatários do digest.
func (s *Servidor) ListDigestRecipients(ctx context.Context, req gen.ListDigestRecipientsRequestObject) (gen.ListDigestRecipientsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	rs, err := s.q().ListarDigestRecipientsV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	out := make([]gen.DigestRecipient, 0, len(rs))
	for _, r := range rs {
		out = append(out, gen.DigestRecipient{ID: r.ID, Name: r.Name, Phone: r.Phone})
	}
	return gen.ListDigestRecipients200JSONResponse(out), nil
}

// linhasNaoVazias quebra um texto multilinha em itens, descartando vazios.
// Os campos objections/next_steps/audit_notes do v1 são texto; o contrato quer
// arrays.
func linhasNaoVazias(texto string) []string {
	if strings.TrimSpace(texto) == "" {
		return []string{}
	}
	var out []string
	for _, l := range strings.Split(texto, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "- "))
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}
