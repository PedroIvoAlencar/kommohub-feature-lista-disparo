package handlers

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// ReplicateConfig copia a configuração de uma conta molde (a do path) para
// outras contas. É o atalho de onboarding da agência: monta uma conta bem
// configurada e replica agente, auditoria, campos, funis, automações e
// cadências para as novas. Tudo DB, escopo de conta em cada destino.

// moldeConfig guarda o que foi lido da conta molde, uma vez, para reaplicar em
// cada destino sem reler.
type moldeConfig struct {
	agente        *dbv1.AiAgent
	diretrizes    string
	temDiretrizes bool
	campos        []dbv1.CustomField
	funis         []funilComEtapas
	automacoes    []dbv1.AutomationRule
	cadencias     []cadenciaComPassos
}

type funilComEtapas struct {
	funil  dbv1.Pipeline
	etapas []dbv1.PipelineStage
}

type cadenciaComPassos struct {
	cadencia dbv1.FollowupCadence
	passos   []dbv1.FollowupStep
}

// ReplicateConfig replica os blocos pedidos para cada conta de destino.
func (s *Servidor) ReplicateConfig(ctx context.Context, req gen.ReplicateConfigRequestObject) (gen.ReplicateConfigResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || len(req.Body.Parts) == 0 || len(req.Body.Targets) == 0 {
		return nil, transport.BadRequest("Informe os blocos e as contas de destino.")
	}
	overwrite := req.Body.Overwrite != nil && *req.Body.Overwrite
	molde := req.AccountID

	// Lê o molde uma vez só.
	cfg, err := s.lerMolde(ctx, molde, req.Body.Parts)
	if err != nil {
		return nil, transport.Interno(err)
	}

	results := make([]gen.ReplicateResult, 0, len(req.Body.Targets))
	for _, target := range req.Body.Targets {
		results = append(results, s.replicarParaDestino(ctx, claims.UserID, molde, target, req.Body.Parts, overwrite, cfg))
	}
	return gen.ReplicateConfig200JSONResponse(gen.ReplicateResponse{Results: results}), nil
}

func (s *Servidor) replicarParaDestino(
	ctx context.Context, usuarioID, molde, target uuid.UUID,
	partes []gen.ReplicatePart, overwrite bool, cfg *moldeConfig,
) gen.ReplicateResult {
	res := gen.ReplicateResult{AccountID: target}
	if nome, err := s.q().BuscarNomeContaV1(ctx, target); err == nil {
		res.Name = nome
	}

	if target == molde {
		return falhaReplicacao(res, "Não dá para replicar a conta molde nela mesma.")
	}
	// O usuário precisa ter acesso ao destino para escrever nele.
	if err := s.conversas.AutorizarLeitura(ctx, usuarioID, target); err != nil {
		return falhaReplicacao(res, "Você não tem acesso a esta conta de destino.")
	}

	cfgDoDestino, nota := s.moldeParaODestino(ctx, target, cfg)

	var detalhes []gen.ReplicatePartResult
	var aplicadas []gen.ReplicatePart
	err := postgres.InTenantTx(ctx, s.pool, target, func(tx pgx.Tx) error {
		var err error
		// Zerados a cada tentativa: transação refeita não pode carregar o que a
		// tentativa anterior somou.
		detalhes, aplicadas, err = aplicarPartes(ctx, dbv1.New(tx), target, partes, overwrite, cfgDoDestino)
		return err
	})
	if err != nil {
		return falhaReplicacao(res, "A cópia falhou nesta conta. Nada foi aplicado aqui.")
	}
	if nota != "" {
		for i := range detalhes {
			if detalhes[i].Part == gen.ReplicatePartAgente && detalhes[i].SkippedReason == nil {
				detalhes[i].Note = &nota
			}
		}
	}
	res.Ok = true
	res.AppliedParts = aplicadas
	res.Detalhes = detalhes
	return res
}

// moldeParaODestino ajusta o molde a UM destino. Hoje só num caso: agente do
// molde num modelo fora da OpenAI (DeepSeek, Hermes) que o destino não pode
// usar — sem a chave, ou sem o Hermes ligado. Copiar o modelo deixaria o
// destino mudo em silêncio — o prompt e o resto vão, e o destino mantém o
// modelo que já tinha (ou o padrão, se não tinha agente).
func (s *Servidor) moldeParaODestino(ctx context.Context, target uuid.UUID, cfg *moldeConfig) (*moldeConfig, string) {
	if cfg.agente == nil || agent.ProvedorDoModelo(cfg.agente.Model) == agent.ProvedorOpenAI {
		return cfg, ""
	}
	if s.modeloUsavel(ctx, target, cfg.agente.Model) == nil {
		return cfg, ""
	}
	provedor := agent.ProvedorDoModelo(cfg.agente.Model)
	manter := modeloPadraoDoAgente
	if atual, err := s.q().BuscarAgenteV1(ctx, target); err == nil && agent.ProvedorDoModelo(atual.Model) != provedor {
		manter = atual.Model
	}
	copia := *cfg
	agente := *cfg.agente
	agente.Model = manter
	copia.agente = &agente
	nome := rotaIA{Provedor: provedor}.nomeDoProvedor()
	return &copia, "o molde usa " + cfg.agente.Model + ", mas esta conta não pode usar o " + nome + " (falta a chave ou a integração) — o modelo ficou " + manter
}

// modeloPadraoDoAgente é o padrão da coluna ai_agents.model.
const modeloPadraoDoAgente = "gpt-4o-mini"

// aplicarPartes copia cada bloco e devolve QUANTOS itens cada um levou.
//
// A contagem existe porque "blocos copiados" não distingue 172 campos de
// nenhum: catorze replicações seguidas de um molde vazio foram reportadas como
// sucesso e ninguém teve como notar.
func aplicarPartes(
	ctx context.Context, q *dbv1.Queries, target uuid.UUID,
	partes []gen.ReplicatePart, overwrite bool, cfg *moldeConfig,
) ([]gen.ReplicatePartResult, []gen.ReplicatePart, error) {
	var detalhes []gen.ReplicatePartResult
	var aplicadas []gen.ReplicatePart

	for _, parte := range partes {
		n := itensNoMolde(parte, cfg)

		// Bloco vazio no molde COM sobrescrever é a combinação que apaga o
		// destino e não põe nada no lugar. Foi assim que uma conta de cliente
		// ficou sem nenhum campo personalizado. Ninguém pede isso: o bloco é
		// pulado e o destino fica como estava.
		if n == 0 && overwrite {
			detalhes = append(detalhes, gen.ReplicatePartResult{
				Part: parte, Items: 0,
				SkippedReason: motivoDePular("o molde não tem nada neste bloco; o destino foi preservado"),
			})
			continue
		}
		if err := aplicarParte(ctx, q, target, parte, overwrite, cfg); err != nil {
			return nil, nil, err
		}
		detalhes = append(detalhes, gen.ReplicatePartResult{Part: parte, Items: n})
		aplicadas = append(aplicadas, parte)
	}
	return detalhes, aplicadas, nil
}

// motivoDePular existe só para o ponteiro; o contrato distingue "sem motivo"
// (bloco aplicado) de "motivo vazio", e nil é o primeiro.
func motivoDePular(s string) *string { return &s }

// lerMolde carrega da conta molde só os blocos pedidos.
func (s *Servidor) lerMolde(ctx context.Context, molde uuid.UUID, partes []gen.ReplicatePart) (*moldeConfig, error) {
	cfg := &moldeConfig{}
	q := s.q()
	pedido := map[gen.ReplicatePart]bool{}
	for _, p := range partes {
		pedido[p] = true
	}

	if pedido[gen.ReplicatePartAgente] {
		if a, err := q.BuscarAgenteV1(ctx, molde); err == nil {
			cfg.agente = &a
		}
	}
	if pedido[gen.ReplicatePartAuditoria] {
		if g, err := q.BuscarDiretrizesV1(ctx, molde); err == nil {
			cfg.diretrizes, cfg.temDiretrizes = g, true
		}
	}
	if pedido[gen.ReplicatePartCampos] {
		for _, ent := range []string{"lead", "contact", "company"} {
			campos, err := q.ListarCamposV1(ctx, dbv1.ListarCamposV1Params{AccountID: molde, Entity: ent})
			if err != nil {
				return nil, err
			}
			cfg.campos = append(cfg.campos, campos...)
		}
	}
	if pedido[gen.ReplicatePartFunis] {
		funis, err := q.ListarFunisV1(ctx, molde)
		if err != nil {
			return nil, err
		}
		for _, f := range funis {
			etapas, err := q.ListarEtapasDoFunilV1(ctx, dbv1.ListarEtapasDoFunilV1Params{AccountID: molde, PipelineID: f.ID})
			if err != nil {
				return nil, err
			}
			cfg.funis = append(cfg.funis, funilComEtapas{funil: f, etapas: etapas})
		}
	}
	if pedido[gen.ReplicatePartAutomacoes] {
		autos, err := q.ListarAutomacoesV1(ctx, molde)
		if err != nil {
			return nil, err
		}
		cfg.automacoes = autos
	}
	if pedido[gen.ReplicatePartCadencias] {
		cads, err := q.ListarCadenciasV1(ctx, molde)
		if err != nil {
			return nil, err
		}
		for _, c := range cads {
			passos, err := q.ListarPassosCadenciaV1(ctx, c.ID)
			if err != nil {
				return nil, err
			}
			cfg.cadencias = append(cfg.cadencias, cadenciaComPassos{cadencia: c, passos: passos})
		}
	}
	return cfg, nil
}

// itensNoMolde diz quantos itens o molde tem no bloco. É o número que vai para a
// tela e o que decide se o bloco é destrutivo à toa.
//
// Agente e auditoria são blocos de UM item (a configuração inteira), então
// contam 1 quando existem — não faria sentido dizer "0 copiados" para um prompt
// que foi copiado.
func itensNoMolde(parte gen.ReplicatePart, cfg *moldeConfig) int {
	switch parte {
	case gen.ReplicatePartAgente:
		if cfg.agente != nil {
			return 1
		}
	case gen.ReplicatePartAuditoria:
		if cfg.temDiretrizes {
			return 1
		}
	case gen.ReplicatePartCampos:
		return len(cfg.campos)
	case gen.ReplicatePartFunis:
		return len(cfg.funis)
	case gen.ReplicatePartAutomacoes:
		return len(cfg.automacoes)
	case gen.ReplicatePartCadencias:
		return len(cfg.cadencias)
	}
	return 0
}

// aplicarParte grava um bloco no destino. Com overwrite, limpa o bloco do
// destino antes de copiar.
func aplicarParte(ctx context.Context, q *dbv1.Queries, target uuid.UUID, parte gen.ReplicatePart, overwrite bool, cfg *moldeConfig) error {
	switch parte {
	case gen.ReplicatePartAgente:
		if cfg.agente == nil {
			return nil
		}
		a := cfg.agente
		return q.UpsertAgenteV1(ctx, dbv1.UpsertAgenteV1Params{
			AccountID: target, Model: a.Model, Temperature: a.Temperature, SystemPrompt: a.SystemPrompt,
			DebounceSeconds: a.DebounceSeconds, BusinessStart: a.BusinessStart, BusinessEnd: a.BusinessEnd,
			Timezone: a.Timezone, MaxToolCalls: a.MaxToolCalls, OptOutWords: a.OptOutWords,
			Active: a.Active, CurrentVersion: a.CurrentVersion, Tools: a.Tools,
		})

	case gen.ReplicatePartAuditoria:
		if !cfg.temDiretrizes {
			return nil
		}
		return q.SalvarDiretrizesV1(ctx, dbv1.SalvarDiretrizesV1Params{ID: target, AuditGuidelines: cfg.diretrizes})

	case gen.ReplicatePartCampos:
		if overwrite {
			if err := q.ApagarCamposDaContaV1(ctx, target); err != nil {
				return err
			}
		}
		for _, c := range cfg.campos {
			if _, err := q.CriarCampoV1(ctx, dbv1.CriarCampoV1Params{
				AccountID: target, Entity: c.Entity, Name: c.Name, FieldType: c.FieldType,
				Required: c.Required, AiFillEnabled: c.AiFillEnabled, AiFillInstruction: c.AiFillInstruction,
				Enums: c.Enums,
			}); err != nil {
				return err
			}
		}

	case gen.ReplicatePartFunis:
		if overwrite {
			if err := q.ApagarEtapasDaContaV1(ctx, target); err != nil {
				return err
			}
			if err := q.ApagarFunisDaContaV1(ctx, target); err != nil {
				return err
			}
		}
		for _, fe := range cfg.funis {
			novo, err := q.CriarFunilV1(ctx, dbv1.CriarFunilV1Params{AccountID: target, Name: fe.funil.Name})
			if err != nil {
				return err
			}
			for i, e := range fe.etapas {
				sort := i32(i)
				if _, err := q.CriarEtapaV1(ctx, dbv1.CriarEtapaV1Params{
					AccountID: target, PipelineID: novo.ID, Name: e.Name, Color: e.Color, Sort: &sort,
				}); err != nil {
					return err
				}
			}
		}

	case gen.ReplicatePartAutomacoes:
		if overwrite {
			if err := q.ApagarAutomacoesDaContaV1(ctx, target); err != nil {
				return err
			}
		}
		for _, a := range cfg.automacoes {
			if _, err := q.CriarAutomacaoV1(ctx, dbv1.CriarAutomacaoV1Params{
				AccountID: target, Name: a.Name, TriggerType: a.TriggerType, TriggerDesc: a.TriggerDesc,
				Conditions: a.Conditions, Actions: a.Actions, Active: a.Active,
			}); err != nil {
				return err
			}
		}

	case gen.ReplicatePartCadencias:
		if overwrite {
			if err := q.ApagarEnrollmentsDasCadenciasDaContaV1(ctx, target); err != nil {
				return err
			}
			if err := q.ApagarPassosDasCadenciasDaContaV1(ctx, target); err != nil {
				return err
			}
			if err := q.ApagarCadenciasDaContaV1(ctx, target); err != nil {
				return err
			}
		}
		for _, cp := range cfg.cadencias {
			c := cp.cadencia
			nova, err := q.CriarCadenciaV1(ctx, dbv1.CriarCadenciaV1Params{
				AccountID: target, Name: c.Name, Description: c.Description,
				Active: c.Active, BusinessHoursOnly: c.BusinessHoursOnly,
			})
			if err != nil {
				return err
			}
			for _, p := range cp.passos {
				if err := q.CriarPassoCadenciaV1(ctx, dbv1.CriarPassoCadenciaV1Params{
					CadenceID: nova.ID, Sort: p.Sort, WaitLabel: p.WaitLabel,
					WaitMinutes: p.WaitMinutes, MessageTemplate: p.MessageTemplate,
				}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func falhaReplicacao(res gen.ReplicateResult, msg string) gen.ReplicateResult {
	res.Ok = false
	m := msg
	res.Error = &m
	return res
}
