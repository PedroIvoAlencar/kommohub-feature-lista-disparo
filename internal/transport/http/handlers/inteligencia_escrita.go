package handlers

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Escrita de inteligência: régua de auditoria e digest diário.

// SetAuditGuidelines grava a régua de auditoria da conta.
func (s *Servidor) SetAuditGuidelines(ctx context.Context, req gen.SetAuditGuidelinesRequestObject) (gen.SetAuditGuidelinesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a régua de auditoria.")
	}
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		return dbv1.New(tx).SalvarDiretrizesV1(ctx, dbv1.SalvarDiretrizesV1Params{
			ID: req.AccountID, AuditGuidelines: req.Body.Guidelines,
		})
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.SetAuditGuidelines200JSONResponse(gen.AuditGuidelines{Guidelines: req.Body.Guidelines}), nil
}

// SetDigestConfig grava (upsert) a configuração do resumo diário.
func (s *Servidor) SetDigestConfig(ctx context.Context, req gen.SetDigestConfigRequestObject) (gen.SetDigestConfigResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a configuração do resumo.")
	}

	var c dbv1.DigestConfig
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		c, err = dbv1.New(tx).SalvarDigestConfigV1(ctx, dbv1.SalvarDigestConfigV1Params{
			AccountID:         req.AccountID,
			Enabled:           req.Body.Enabled,
			Hour:              horaParaHH(req.Body.Hour),
			ReportSections:    secoesParaJSON(req.Body.Sections),
			ReportInstruction: deref(req.Body.Instruction),
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	cfg := gen.DigestConfig{
		Enabled:  c.Enabled,
		Hour:     int(hhParaHora(c.Hour)),
		Sections: secoesDoDigest([]byte(c.ReportSections)),
	}
	if c.ReportInstruction != "" {
		ins := c.ReportInstruction
		cfg.Instruction = &ins
	}
	return gen.SetDigestConfig200JSONResponse(cfg), nil
}

// AddDigestRecipient adiciona um destinatário ao digest.
func (s *Servidor) AddDigestRecipient(ctx context.Context, req gen.AddDigestRecipientRequestObject) (gen.AddDigestRecipientResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Phone == "" {
		return nil, transport.BadRequest("Informe o telefone do destinatário.")
	}
	var r dbv1.DigestRecipient
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		r, err = dbv1.New(tx).AdicionarDigestRecipientV1(ctx, dbv1.AdicionarDigestRecipientV1Params{
			AccountID: req.AccountID, Name: req.Body.Name, Phone: req.Body.Phone,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.AddDigestRecipient201JSONResponse(gen.DigestRecipient{ID: r.ID, Name: r.Name, Phone: r.Phone}), nil
}

// DeleteDigestRecipient remove um destinatário do digest.
func (s *Servidor) DeleteDigestRecipient(ctx context.Context, req gen.DeleteDigestRecipientRequestObject) (gen.DeleteDigestRecipientResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var linhas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).ExcluirDigestRecipientV1(ctx, dbv1.ExcluirDigestRecipientV1Params{
			ID: req.RecipientID, AccountID: req.AccountID,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Destinatário não encontrado.")
	}
	return gen.DeleteDigestRecipient204Response{}, nil
}

// ---------------------------------------------------------------- auxiliares

// horaParaHH escreve a hora inteira (0-23) no formato "HH:00" que o schema usa.
func horaParaHH(h int) string {
	if h < 0 || h > 23 {
		h = 19
	}
	return fmt.Sprintf("%02d:00", h)
}

// secoesParaJSON grava TODAS as seções conhecidas com seu bool. Precisa ser
// explícito: o leitor considera "ausente" como ligada, então desligar uma
// seção exige gravá-la como false.
func secoesParaJSON(ligadas []gen.DigestSection) string {
	todas := []gen.DigestSection{
		gen.DigestSectionNumeros, gen.DigestSectionSentimento,
		gen.DigestSectionAuditoria, gen.DigestSectionDestaques, gen.DigestSectionProblemas,
	}
	set := map[gen.DigestSection]bool{}
	for _, s := range ligadas {
		set[s] = true
	}
	m := map[string]bool{}
	for _, s := range todas {
		m[string(s)] = set[s]
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
