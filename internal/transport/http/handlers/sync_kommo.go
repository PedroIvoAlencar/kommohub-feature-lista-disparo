package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

var entidadesKommo = []account.Entidade{
	account.EntidadeLead, account.EntidadeContato, account.EntidadeEmpresa,
}

// RunSyncImport puxa o catálogo do Kommo e atualiza o espelho local. É o "pull":
// o Kommo é a fonte da verdade, então tudo que vem de lá nasce/fica 'synced'.
//
// As leituras do Kommo acontecem antes da transação — segurar a transação
// aberta durante várias chamadas HTTP prenderia uma conexão do pool à toa.
func (s *Servidor) RunSyncImport(ctx context.Context, req gen.RunSyncImportRequestObject) (gen.RunSyncImportResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	kommo, err := s.kommoDaConta(ctx, claims.UserID, req.AccountID)
	if errors.Is(err, credencial.ErrNaoConfigurada) {
		return nil, transport.BadRequest("Conecte o Kommo desta conta em Configurações antes de sincronizar.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	// 1) Lê tudo do Kommo (fora da transação).
	funis, err := kommo.ListarFunis(ctx)
	if err != nil {
		return nil, erroDeKommo(err)
	}
	catalogo := make([]CatalogoFunil, 0, len(funis))
	for _, f := range funis {
		if f.ExternoID == nil {
			continue
		}
		etapas, err := kommo.ListarEtapas(ctx, *f.ExternoID)
		if err != nil {
			return nil, erroDeKommo(err)
		}
		catalogo = append(catalogo, CatalogoFunil{Funil: f, Etapas: etapas})
	}
	var campos []account.Campo
	var tags []account.Tag
	for _, ent := range entidadesKommo {
		cs, err := kommo.ListarCampos(ctx, ent)
		if err != nil {
			return nil, erroDeKommo(err)
		}
		campos = append(campos, cs...)
		ts, err := kommo.ListarTags(ctx, ent)
		if err != nil {
			return nil, erroDeKommo(err)
		}
		tags = append(tags, ts...)
	}

	// 2) Grava o espelho numa transação só.
	var nFunis, nEtapas, nCampos, nTags int
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		if nFunis, nEtapas, err = gravarFunisEEtapas(ctx, q, req.AccountID, catalogo); err != nil {
			return err
		}
		for _, c := range campos {
			if c.ExternoID == nil {
				continue
			}
			if err := upsertCampoImport(ctx, q, req.AccountID, c); err != nil {
				return err
			}
			nCampos++
		}
		for _, tg := range tags {
			if tg.ExternoID == nil {
				continue
			}
			if err := upsertTagImport(ctx, q, req.AccountID, tg); err != nil {
				return err
			}
			nTags++
		}
		return nil
	})
	if err != nil {
		return nil, transport.Interno(err)
	}

	// Aponta o Kommo para a nossa URL de eventos (lead criado, etapa alterada),
	// que alimenta as automações. Best-effort: um webhook recusado não invalida
	// a importação que já foi gravada.
	webhookOK := false
	if s.publicURL != "" {
		url := strings.TrimRight(s.publicURL, "/") + "/webhooks/kommo/" + req.AccountID.String()
		if err := kommo.RegistrarWebhook(ctx, url, []string{"add_lead", "status_lead"}); err == nil {
			webhookOK = true
		}
	}

	agora := time.Now()
	return gen.RunSyncImport200JSONResponse(gen.SyncImportResponse{
		Pipelines:         nFunis,
		Stages:            nEtapas,
		Fields:            nCampos,
		Tags:              nTags,
		WebhookRegistered: webhookOK,
		FinishedAt:        &agora,
	}), nil
}

func upsertFunilImport(ctx context.Context, q *dbv1.Queries, conta uuid.UUID, f account.Funil) (uuid.UUID, error) {
	ext := f.ExternoID
	if achado, err := q.BuscarFunilPorExternoV1(ctx, dbv1.BuscarFunilPorExternoV1Params{AccountID: conta, ExternalID: ext}); err == nil {
		return achado.ID, q.AtualizarFunilSyncV1(ctx, dbv1.AtualizarFunilSyncV1Params{
			ID: achado.ID, AccountID: conta, Name: f.Nome, Sort: i32(f.Ordem),
		})
	}
	novo, err := q.InserirFunilSyncV1(ctx, dbv1.InserirFunilSyncV1Params{
		AccountID: conta, ExternalID: ext, Name: f.Nome, Sort: i32(f.Ordem),
	})
	if err != nil {
		return uuid.Nil, err
	}
	return novo.ID, nil
}

// CatalogoFunil é um funil do Kommo com as etapas dele — o que o import lê
// antes de gravar.
type CatalogoFunil struct {
	Funil  account.Funil
	Etapas []account.Etapa
}

// gravarFunisEEtapas espelha o catálogo na transação de quem chama.
func gravarFunisEEtapas(ctx context.Context, q *dbv1.Queries, conta uuid.UUID, catalogo []CatalogoFunil) (nFunis, nEtapas int, err error) {
	for _, fk := range catalogo {
		localID, err := upsertFunilImport(ctx, q, conta, fk.Funil)
		if err != nil {
			return nFunis, nEtapas, err
		}
		nFunis++
		for _, e := range fk.Etapas {
			if e.ExternoID == nil {
				continue
			}
			if err := upsertEtapaImport(ctx, q, conta, localID, e); err != nil {
				return nFunis, nEtapas, err
			}
			nEtapas++
		}
	}
	return nFunis, nEtapas, nil
}

// RessincronizarFunisEEtapas relê funis e etapas do Kommo e reescreve o espelho
// local — a metade de catálogo do "Sincronizar" do painel, sem passar por HTTP.
//
// Existe para a ferramenta de manutenção: quando o espelho fica errado (foi o
// caso das etapas de sistema 142/143, que um funil roubava do outro), o conserto
// é reler a fonte da verdade, não remendar linha a linha no banco.
func (s *Servidor) RessincronizarFunisEEtapas(ctx context.Context, contaID uuid.UUID, kc account.KommoClient) (nFunis, nEtapas int, err error) {
	funis, err := kc.ListarFunis(ctx)
	if err != nil {
		return 0, 0, err
	}
	catalogo := make([]CatalogoFunil, 0, len(funis))
	for _, f := range funis {
		if f.ExternoID == nil {
			continue
		}
		etapas, err := kc.ListarEtapas(ctx, *f.ExternoID)
		if err != nil {
			return 0, 0, err
		}
		catalogo = append(catalogo, CatalogoFunil{Funil: f, Etapas: etapas})
	}
	err = postgres.InTenantTx(ctx, s.pool, contaID, func(tx pgx.Tx) error {
		var e error
		nFunis, nEtapas, e = gravarFunisEEtapas(ctx, dbv1.New(tx), contaID, catalogo)
		return e
	})
	return nFunis, nEtapas, err
}

// upsertEtapaImport casa a etapa DENTRO do funil: os status de fechamento do
// Kommo (142 ganha, 143 perdida) repetem o id em todos os funis da conta, e
// casar só por external_id fazia um funil roubar a etapa do outro.
func upsertEtapaImport(ctx context.Context, q *dbv1.Queries, conta, pipeline uuid.UUID, e account.Etapa) error {
	if achado, err := q.BuscarEtapaPorExternoNoFunilV1(ctx, dbv1.BuscarEtapaPorExternoNoFunilV1Params{
		AccountID: conta, PipelineID: pipeline, ExternalID: e.ExternoID,
	}); err == nil {
		return q.AtualizarEtapaSyncV1(ctx, dbv1.AtualizarEtapaSyncV1Params{
			ID: achado.ID, AccountID: conta, PipelineID: pipeline, Name: e.Nome, Color: e.Cor, Sort: i32(e.Ordem),
		})
	}
	return q.InserirEtapaSyncV1(ctx, dbv1.InserirEtapaSyncV1Params{
		AccountID: conta, PipelineID: pipeline, ExternalID: e.ExternoID, Name: e.Nome, Color: e.Cor, Sort: i32(e.Ordem),
	})
}

func upsertCampoImport(ctx context.Context, q *dbv1.Queries, conta uuid.UUID, c account.Campo) error {
	if achado, err := q.BuscarCampoPorExternoV1(ctx, dbv1.BuscarCampoPorExternoV1Params{AccountID: conta, ExternalID: c.ExternoID}); err == nil {
		return q.AtualizarCampoSyncV1(ctx, dbv1.AtualizarCampoSyncV1Params{
			ID: achado.ID, AccountID: conta, Name: c.Nome, FieldType: string(c.Tipo), Required: c.Obrigatorio,
		})
	}
	return q.InserirCampoSyncV1(ctx, dbv1.InserirCampoSyncV1Params{
		AccountID: conta, ExternalID: c.ExternoID, Entity: string(c.Entidade), Name: c.Nome,
		FieldType: string(c.Tipo), Required: c.Obrigatorio, Sort: 0,
	})
}

func upsertTagImport(ctx context.Context, q *dbv1.Queries, conta uuid.UUID, tg account.Tag) error {
	if achado, err := q.BuscarTagPorExternoV1(ctx, dbv1.BuscarTagPorExternoV1Params{AccountID: conta, ExternalID: tg.ExternoID}); err == nil {
		return q.AtualizarTagSyncV1(ctx, dbv1.AtualizarTagSyncV1Params{ID: achado.ID, AccountID: conta, Name: tg.Nome})
	}
	return q.InserirTagSyncV1(ctx, dbv1.InserirTagSyncV1Params{
		AccountID: conta, ExternalID: tg.ExternoID, Entity: string(tg.Entidade), Name: tg.Nome,
	})
}

// ApplySyncChanges empurra as mudanças locais para o Kommo. Cada item é uma
// chamada ao Kommo seguida da marcação local; uma falha não aborta o lote (o
// Kommo é externo e pode recusar um item específico).
func (s *Servidor) ApplySyncChanges(ctx context.Context, req gen.ApplySyncChangesRequestObject) (gen.ApplySyncChangesResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	kommo, err := s.kommoDaConta(ctx, claims.UserID, req.AccountID)
	if errors.Is(err, credencial.ErrNaoConfigurada) {
		return nil, transport.BadRequest("Conecte o Kommo desta conta em Configurações antes de sincronizar.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}

	aplicadas := 0
	falhas := make([]gen.SyncFailure, 0)
	falhar := func(id uuid.UUID, nome, motivo string) {
		falhas = append(falhas, gen.SyncFailure{EntityID: id, Name: nome, Error: motivo})
	}

	// Etapas.
	etapas, err := s.q().ListarEtapasPendentesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	for _, e := range etapas {
		if e.FunilExternoID == nil {
			falhar(e.ID, e.Name, "O funil desta etapa ainda não existe no Kommo. Importe ou crie o funil no Kommo primeiro.")
			continue
		}
		if e.ExternalID == nil {
			ext, err := kommo.CriarEtapa(ctx, *e.FunilExternoID, e.Name, int(e.Sort))
			if err != nil {
				falhar(e.ID, e.Name, motivoKommo(err))
				continue
			}
			if err := s.marcarEtapaSynced(ctx, req.AccountID, e.ID, &ext); err != nil {
				falhar(e.ID, e.Name, "Criado no Kommo, mas falhou ao marcar como sincronizado localmente.")
				continue
			}
		} else {
			if err := kommo.AtualizarEtapa(ctx, *e.ExternalID, e.Name, int(e.Sort)); err != nil {
				falhar(e.ID, e.Name, motivoKommo(err))
				continue
			}
			_ = s.marcarEtapaSynced(ctx, req.AccountID, e.ID, e.ExternalID)
		}
		aplicadas++
	}

	// Campos.
	campos, err := s.q().ListarCamposPendentesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	for _, c := range campos {
		if c.ExternalID == nil {
			ext, err := kommo.CriarCampo(ctx, account.Entidade(c.Entity), c.Name, account.TipoCampo(c.FieldType))
			if err != nil {
				falhar(c.ID, c.Name, motivoKommo(err))
				continue
			}
			if err := s.marcarCampoSynced(ctx, req.AccountID, c.ID, &ext); err != nil {
				falhar(c.ID, c.Name, "Criado no Kommo, mas falhou ao marcar como sincronizado localmente.")
				continue
			}
		} else {
			if err := kommo.AtualizarCampo(ctx, *c.ExternalID, c.Name, c.Required); err != nil {
				falhar(c.ID, c.Name, motivoKommo(err))
				continue
			}
			_ = s.marcarCampoSynced(ctx, req.AccountID, c.ID, c.ExternalID)
		}
		aplicadas++
	}

	// Tags: o Kommo não tem escrita de catálogo de tags (só adicionar tag a um
	// lead). Reportamos como falha explícita em vez de fingir que foi.
	tags, err := s.q().ListarTagsPendentesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	for _, tg := range tags {
		falhar(tg.ID, tg.Name, "O Kommo não permite criar tags de catálogo pela API; elas surgem ao serem usadas.")
	}

	// Registra a operação (o schema só aceita 'diff' e 'apply').
	resumo, _ := json.Marshal(map[string]int{"aplicadas": aplicadas, "falhas": len(falhas)})
	_ = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		return dbv1.New(tx).RegistrarSyncOpV1(ctx, dbv1.RegistrarSyncOpV1Params{
			AccountID: req.AccountID, Kind: "apply", Status: statusDaAplicacao(len(falhas)), Summary: resumo,
		})
	})

	return gen.ApplySyncChanges200JSONResponse(gen.SyncApplyResponse{Applied: aplicadas, Failed: falhas}), nil
}

func (s *Servidor) marcarEtapaSynced(ctx context.Context, conta, etapa uuid.UUID, ext *int64) error {
	return postgres.InTenantTx(ctx, s.pool, conta, func(tx pgx.Tx) error {
		return dbv1.New(tx).MarcarEtapaSyncedV1(ctx, dbv1.MarcarEtapaSyncedV1Params{ID: etapa, AccountID: conta, ExternalID: ext})
	})
}

func (s *Servidor) marcarCampoSynced(ctx context.Context, conta, campo uuid.UUID, ext *int64) error {
	return postgres.InTenantTx(ctx, s.pool, conta, func(tx pgx.Tx) error {
		return dbv1.New(tx).MarcarCampoSyncedV1(ctx, dbv1.MarcarCampoSyncedV1Params{ID: campo, AccountID: conta, ExternalID: ext})
	})
}

func statusDaAplicacao(falhas int) string {
	if falhas > 0 {
		return "parcial"
	}
	return "ok"
}

// motivoKommo devolve uma mensagem curta de usuário para uma falha vinda do
// Kommo, sem vazar detalhes internos do erro.
func motivoKommo(_ error) string {
	return "O Kommo recusou a alteração. Tente de novo em instantes."
}
