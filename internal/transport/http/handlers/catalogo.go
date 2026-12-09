package handlers

import (
	"context"
	"encoding/json"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Funis, etapas, campos e tags — lidos do espelho local que o sync do Kommo já
// preencheu. As telas de Funis & Etapas e Campos consomem estes endpoints.

// ListPipelines lista os funis da conta.
func (s *Servidor) ListPipelines(ctx context.Context, req gen.ListPipelinesRequestObject) (gen.ListPipelinesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	funis, err := s.q().ListarFunisV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}

	// Uma consulta só para as contagens de etapa por funil.
	etapas, _ := s.q().ListarTodasEtapasV1(ctx, req.AccountID)
	contagem := map[[16]byte]int{}
	for _, e := range etapas {
		contagem[e.PipelineID]++
	}

	out := make([]gen.Pipeline, 0, len(funis))
	for _, f := range funis {
		n := contagem[f.ID]
		out = append(out, paraFunilV1(f, &n))
	}
	return gen.ListPipelines200JSONResponse(out), nil
}

// ListStages lista as etapas de um funil.
func (s *Servidor) ListStages(ctx context.Context, req gen.ListStagesRequestObject) (gen.ListStagesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	etapas, err := s.q().ListarEtapasDoFunilV1(ctx, dbv1.ListarEtapasDoFunilV1Params{
		AccountID:  req.AccountID,
		PipelineID: req.PipelineID,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ListStages200JSONResponse(paraEtapas(etapas)), nil
}

// ListAllStages lista todas as etapas da conta, de todos os funis.
func (s *Servidor) ListAllStages(ctx context.Context, req gen.ListAllStagesRequestObject) (gen.ListAllStagesResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	etapas, err := s.q().ListarTodasEtapasV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ListAllStages200JSONResponse(paraEtapas(etapas)), nil
}

// GetStageLeadCounts devolve quantos leads há por etapa.
func (s *Servidor) GetStageLeadCounts(ctx context.Context, req gen.GetStageLeadCountsRequestObject) (gen.GetStageLeadCountsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	// A contagem do v1 é por rótulo de etapa (a coluna conversations.stage é
	// texto). Casamos por nome com as etapas do funil.
	linhas, err := s.q().ContarLeadsPorEtapaV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	etapas, _ := s.q().ListarEtapasDoFunilV1(ctx, dbv1.ListarEtapasDoFunilV1Params{
		AccountID: req.AccountID, PipelineID: req.PipelineID,
	})
	porNome := map[string]int64{}
	for _, l := range linhas {
		porNome[l.Stage] = l.Total
	}
	counts := map[string]int{}
	for _, e := range etapas {
		counts[e.ID.String()] = int(porNome[e.Name])
	}
	return gen.GetStageLeadCounts200JSONResponse(gen.LeadCountsResponse{Counts: counts}), nil
}

// ListFields lista os campos personalizados de uma entidade.
func (s *Servidor) ListFields(ctx context.Context, req gen.ListFieldsRequestObject) (gen.ListFieldsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	entidade := "lead"
	if req.Params.Entity != nil {
		entidade = string(*req.Params.Entity)
	}
	campos, err := s.q().ListarCamposV1(ctx, dbv1.ListarCamposV1Params{
		AccountID: req.AccountID, Entity: entidade,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	out := make([]gen.CustomField, 0, len(campos))
	for _, c := range campos {
		out = append(out, paraCampoV1(c))
	}
	return gen.ListFields200JSONResponse(out), nil
}

// ListTags lista as tags de uma entidade.
func (s *Servidor) ListTags(ctx context.Context, req gen.ListTagsRequestObject) (gen.ListTagsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	entidade := "lead"
	if req.Params.Entity != nil {
		entidade = string(*req.Params.Entity)
	}
	tags, err := s.q().ListarTagsV1(ctx, dbv1.ListarTagsV1Params{
		AccountID: req.AccountID, Entity: entidade,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	out := make([]gen.Tag, 0, len(tags))
	for _, t := range tags {
		tag := gen.Tag{ID: t.ID, Name: t.Name, Entity: entidadeDoContrato(t.Entity)}
		if t.ExternalID != nil {
			ext := int64Str(*t.ExternalID)
			tag.ExternalID = &ext
		}
		out = append(out, tag)
	}
	return gen.ListTags200JSONResponse(out), nil
}

// ---------------------------------------------------------------- auxiliares

func paraEtapas(etapas []dbv1.PipelineStage) []gen.Stage {
	out := make([]gen.Stage, 0, len(etapas))
	for _, e := range etapas {
		out = append(out, paraEtapaV1(e))
	}
	return out
}

// paraFunilV1 mapeia um funil. stageCount é opcional (nil quando o chamador não
// tem a contagem à mão, como logo após criar).
func paraFunilV1(f dbv1.Pipeline, stageCount *int) gen.Pipeline {
	p := gen.Pipeline{
		ID:         f.ID,
		Name:       f.Name,
		Sort:       int(f.Sort),
		StageCount: stageCount,
		SyncState:  gen.SyncStateSynced,
	}
	if f.ExternalID != nil {
		ext := int64Str(*f.ExternalID)
		p.ExternalID = &ext
	}
	return p
}

func paraEtapaV1(e dbv1.PipelineStage) gen.Stage {
	st := gen.Stage{
		ID:         e.ID,
		PipelineID: e.PipelineID,
		Name:       e.Name,
		Sort:       int(e.Sort),
		SyncState:  syncStateDoContrato(e.SyncState),
	}
	if e.Color != "" {
		cor := e.Color
		st.Color = &cor
	}
	if e.ExternalID != nil {
		ext := int64Str(*e.ExternalID)
		st.ExternalID = &ext
	}
	return st
}

func paraCampoV1(c dbv1.CustomField) gen.CustomField {
	f := gen.CustomField{
		ID:            c.ID,
		Name:          c.Name,
		Entity:        entidadeDoContrato(c.Entity),
		FieldType:     fieldTypeDoContrato(c.FieldType),
		Required:      c.Required,
		AiFillEnabled: c.AiFillEnabled,
		SyncState:     syncStateDoContrato(c.SyncState),
	}
	if c.AiFillInstruction != "" {
		ins := c.AiFillInstruction
		f.AiFillInstruction = &ins
	}
	if c.ExternalID != nil {
		ext := int64Str(*c.ExternalID)
		f.ExternalID = &ext
	}
	f.Options = opcoesDeCampo(c.Enums)
	return f
}

// opcoesDeCampo lê o jsonb `enums` (as opções de um select/multiselect).
func opcoesDeCampo(raw json.RawMessage) []gen.FieldOption {
	if len(raw) == 0 {
		return nil
	}
	// O v1 guarda um array de strings ou de {id,value}. Aceita os dois.
	var strs []string
	if err := json.Unmarshal(raw, &strs); err == nil {
		out := make([]gen.FieldOption, 0, len(strs))
		for _, v := range strs {
			val := v
			out = append(out, gen.FieldOption{Value: val})
		}
		return out
	}
	var objs []struct {
		ID    *int64 `json:"id"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &objs); err == nil {
		out := make([]gen.FieldOption, 0, len(objs))
		for _, o := range objs {
			opt := gen.FieldOption{Value: o.Value}
			out = append(out, opt)
		}
		return out
	}
	return nil
}
