package handlers

import (
	"context"

	"github.com/agenciabs7/kommohub/api/gen"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Sincronização com o Kommo (fase 3): pré-visualizar o que mudou localmente
// (diff), puxar o catálogo do Kommo (import) e empurrar as mudanças locais
// (apply). O catálogo local é um espelho; o Kommo é a fonte da verdade.

// GetSyncDiff lista as mudanças locais ainda não empurradas para o Kommo —
// etapas, campos e tags com sync_state diferente de 'synced'. É pré-visualização
// pura: não fala com o Kommo, só lê o espelho local.
func (s *Servidor) GetSyncDiff(ctx context.Context, req gen.GetSyncDiffRequestObject) (gen.GetSyncDiffResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}

	changes := make([]gen.SyncChange, 0)

	etapas, err := s.q().ListarEtapasPendentesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	for _, e := range etapas {
		changes = append(changes, gen.SyncChange{
			Entity:     gen.SyncChangeEntityStage,
			EntityID:   e.ID,
			Name:       e.Name,
			Operation:  operacaoDeSync(e.ExternalID),
			SyncState:  syncStateDoContrato(e.SyncState),
			ExternalID: externoOpcional(e.ExternalID),
		})
	}

	campos, err := s.q().ListarCamposPendentesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	for _, c := range campos {
		changes = append(changes, gen.SyncChange{
			Entity:     gen.SyncChangeEntityField,
			EntityID:   c.ID,
			Name:       c.Name,
			Operation:  operacaoDeSync(c.ExternalID),
			SyncState:  syncStateDoContrato(c.SyncState),
			ExternalID: externoOpcional(c.ExternalID),
		})
	}

	tags, err := s.q().ListarTagsPendentesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	for _, tg := range tags {
		changes = append(changes, gen.SyncChange{
			Entity:     gen.SyncChangeEntityTag,
			EntityID:   tg.ID,
			Name:       tg.Name,
			Operation:  operacaoDeSync(tg.ExternalID),
			SyncState:  syncStateDoContrato(tg.SyncState),
			ExternalID: externoOpcional(tg.ExternalID),
		})
	}

	return gen.GetSyncDiff200JSONResponse(gen.SyncDiffResponse{
		Changes: changes,
		Count:   len(changes),
	}), nil
}

// operacaoDeSync deduz o que a mudança fará no Kommo: sem external_id, o item
// nasceu aqui e será criado; com external_id, foi editado aqui e será atualizado.
func operacaoDeSync(externoID *int64) gen.SyncChangeOperation {
	if externoID == nil {
		return gen.Create
	}
	return gen.Update
}

func externoOpcional(externoID *int64) *string {
	if externoID == nil {
		return nil
	}
	s := int64Str(*externoID)
	return &s
}
