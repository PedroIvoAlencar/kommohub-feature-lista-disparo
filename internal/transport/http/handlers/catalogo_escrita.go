package handlers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Escrita do catálogo: criar, editar, reordenar e apagar funis, etapas e
// campos. Tudo escopo de conta, dentro de InTenantTx.

// ---------------------------------------------------------------- funis

// CreatePipeline cria um funil.
func (s *Servidor) CreatePipeline(ctx context.Context, req gen.CreatePipelineRequestObject) (gen.CreatePipelineResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o nome do funil.")
	}
	var f dbv1.Pipeline
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		f, err = dbv1.New(tx).CriarFunilV1(ctx, dbv1.CriarFunilV1Params{AccountID: req.AccountID, Name: req.Body.Name})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	zero := 0
	return gen.CreatePipeline201JSONResponse(paraFunilV1(f, &zero)), nil
}

// UpdatePipeline renomeia um funil.
func (s *Servidor) UpdatePipeline(ctx context.Context, req gen.UpdatePipelineRequestObject) (gen.UpdatePipelineResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o novo nome do funil.")
	}
	var f dbv1.Pipeline
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		f, err = dbv1.New(tx).AtualizarFunilV1(ctx, dbv1.AtualizarFunilV1Params{
			ID: req.PipelineID, AccountID: req.AccountID, Name: req.Body.Name,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Funil não encontrado.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdatePipeline200JSONResponse(paraFunilV1(f, nil)), nil
}

// DeletePipeline apaga um funil vazio. Recusa (409) se ainda houver etapas,
// para não levar as etapas em cascata sem o usuário perceber (lacuna 15 —
// ação destrutiva precisa ser explícita).
func (s *Servidor) DeletePipeline(ctx context.Context, req gen.DeletePipelineRequestObject) (gen.DeletePipelineResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	n, err := s.q().ContarEtapasDoFunilV1(ctx, dbv1.ContarEtapasDoFunilV1Params{PipelineID: req.PipelineID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if n > 0 {
		return nil, transport.Conflict("funil_com_etapas", "Este funil ainda tem etapas. Apague ou mova as etapas antes de excluir o funil.")
	}
	var linhas int64
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).ExcluirFunilV1(ctx, dbv1.ExcluirFunilV1Params{ID: req.PipelineID, AccountID: req.AccountID})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Funil não encontrado.")
	}
	return gen.DeletePipeline204Response{}, nil
}

// ---------------------------------------------------------------- etapas

// CreateStage cria uma etapa num funil.
func (s *Servidor) CreateStage(ctx context.Context, req gen.CreateStageRequestObject) (gen.CreateStageResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o nome da etapa.")
	}
	// O funil precisa ser da conta.
	if _, err := s.q().BuscarFunilV1(ctx, dbv1.BuscarFunilV1Params{ID: req.PipelineID, AccountID: req.AccountID}); err != nil {
		return nil, transport.NotFound("Funil não encontrado.")
	}

	params := dbv1.CriarEtapaV1Params{
		AccountID:  req.AccountID,
		PipelineID: req.PipelineID,
		Name:       req.Body.Name,
		Color:      corDaEtapa(req.Body.Color),
	}
	if req.Body.Sort != nil {
		v := i32(*req.Body.Sort)
		params.Sort = &v
	}
	var e dbv1.PipelineStage
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		e, err = dbv1.New(tx).CriarEtapaV1(ctx, params)
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateStage201JSONResponse(paraEtapaV1(e)), nil
}

// UpdateStage edita nome e/ou cor de uma etapa.
func (s *Servidor) UpdateStage(ctx context.Context, req gen.UpdateStageRequestObject) (gen.UpdateStageResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || (req.Body.Name == nil && req.Body.Color == nil) {
		return nil, transport.BadRequest("Informe o que muda na etapa.")
	}
	var e dbv1.PipelineStage
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		e, err = dbv1.New(tx).AtualizarEtapaV1(ctx, dbv1.AtualizarEtapaV1Params{
			ID: req.StageID, AccountID: req.AccountID, Name: req.Body.Name, Color: req.Body.Color,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Etapa não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateStage200JSONResponse(paraEtapaV1(e)), nil
}

// ReorderStages regrava o sort de todas as etapas do funil numa transação.
// Corrige a lacuna 02: a reordenação da v1 não persistia.
func (s *Servidor) ReorderStages(ctx context.Context, req gen.ReorderStagesRequestObject) (gen.ReorderStagesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || len(req.Body.StageIds) == 0 {
		return nil, transport.BadRequest("Informe a ordem das etapas.")
	}

	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		for i, id := range req.Body.StageIds {
			if err := q.ReordenarEtapaV1(ctx, dbv1.ReordenarEtapaV1Params{
				ID: id, AccountID: req.AccountID, PipelineID: req.PipelineID, Sort: i32(i),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	etapas, err := s.q().ListarEtapasDoFunilV1(ctx, dbv1.ListarEtapasDoFunilV1Params{AccountID: req.AccountID, PipelineID: req.PipelineID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ReorderStages200JSONResponse(paraEtapas(etapas)), nil
}

// DeleteStage apaga uma etapa.
func (s *Servidor) DeleteStage(ctx context.Context, req gen.DeleteStageRequestObject) (gen.DeleteStageResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var linhas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).ExcluirEtapaV1(ctx, dbv1.ExcluirEtapaV1Params{ID: req.StageID, AccountID: req.AccountID})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Etapa não encontrada.")
	}
	return gen.DeleteStage204Response{}, nil
}

// ---------------------------------------------------------------- campos

// CreateField cria um campo personalizado.
func (s *Servidor) CreateField(ctx context.Context, req gen.CreateFieldRequestObject) (gen.CreateFieldResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o nome do campo.")
	}
	aiOn := req.Body.AiFillEnabled != nil && *req.Body.AiFillEnabled
	instr := deref(req.Body.AiFillInstruction)
	if aiOn && instr == "" {
		return nil, transport.BadRequest("Descreva o que a IA deve extrair para este campo.")
	}

	params := dbv1.CriarCampoV1Params{
		AccountID:         req.AccountID,
		Entity:            string(req.Body.Entity),
		Name:              req.Body.Name,
		FieldType:         string(req.Body.FieldType),
		Required:          req.Body.Required != nil && *req.Body.Required,
		AiFillEnabled:     aiOn,
		AiFillInstruction: instr,
		Enums:             opcoesParaJSON(req.Body.Options),
	}
	var c dbv1.CustomField
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		c, err = dbv1.New(tx).CriarCampoV1(ctx, params)
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateField201JSONResponse(paraCampoV1(c)), nil
}

// UpdateField edita um campo personalizado (parcial).
func (s *Servidor) UpdateField(ctx context.Context, req gen.UpdateFieldRequestObject) (gen.UpdateFieldResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que muda no campo.")
	}

	params := dbv1.AtualizarCampoV1Params{
		ID:                req.FieldID,
		AccountID:         req.AccountID,
		Name:              req.Body.Name,
		Required:          req.Body.Required,
		AiFillEnabled:     req.Body.AiFillEnabled,
		AiFillInstruction: req.Body.AiFillInstruction,
	}
	if req.Body.FieldType != nil {
		ft := string(*req.Body.FieldType)
		params.FieldType = &ft
	}
	if req.Body.Options != nil {
		params.Enums = opcoesParaJSON(req.Body.Options)
	}
	var c dbv1.CustomField
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		c, err = dbv1.New(tx).AtualizarCampoV1(ctx, params)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Campo não encontrado.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateField200JSONResponse(paraCampoV1(c)), nil
}

// DeleteField apaga um campo personalizado.
func (s *Servidor) DeleteField(ctx context.Context, req gen.DeleteFieldRequestObject) (gen.DeleteFieldResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var linhas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).ExcluirCampoV1(ctx, dbv1.ExcluirCampoV1Params{ID: req.FieldID, AccountID: req.AccountID})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Campo não encontrado.")
	}
	return gen.DeleteField204Response{}, nil
}

// ---------------------------------------------------------------- auxiliares

// corDaEtapa aplica a cor padrão do schema quando o cliente não manda uma.
func corDaEtapa(cor *string) string {
	if cor != nil && *cor != "" {
		return *cor
	}
	return "#94A3B8"
}

// opcoesParaJSON serializa as opções de um select para o jsonb `enums`, no
// formato de array de strings que o leitor (opcoesDeCampo) entende.
func opcoesParaJSON(opcoes []string) []byte {
	if len(opcoes) == 0 {
		return []byte("[]")
	}
	b, err := json.Marshal(opcoes)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
