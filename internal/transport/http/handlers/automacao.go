package handlers

import (
	"context"
	"encoding/json"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Automações e seu histórico de execução.

// ListAutomations lista as regras de automação da conta.
func (s *Servidor) ListAutomations(ctx context.Context, req gen.ListAutomationsRequestObject) (gen.ListAutomationsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	regras, err := s.q().ListarAutomacoesV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.Automation, 0, len(regras))
	for _, r := range regras {
		itens = append(itens, paraAutomacao(r))
	}
	return gen.ListAutomations200JSONResponse(gen.AutomationPage{
		Items: itens, Total: int64(len(itens)), Page: 1, PerPage: len(itens), HasNext: false,
	}), nil
}

// GetAutomation detalha uma regra.
func (s *Servidor) GetAutomation(ctx context.Context, req gen.GetAutomationRequestObject) (gen.GetAutomationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	r, err := s.q().BuscarAutomacaoV1(ctx, dbv1.BuscarAutomacaoV1Params{ID: req.AutomationID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Automação não encontrada.")
	}
	return gen.GetAutomation200JSONResponse(paraAutomacao(r)), nil
}

// ListAutomationRuns lista o histórico de execuções de uma regra.
func (s *Servidor) ListAutomationRuns(ctx context.Context, req gen.ListAutomationRunsRequestObject) (gen.ListAutomationRunsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	runs, err := s.q().ListarRunsAutomacaoV1(ctx, dbv1.ListarRunsAutomacaoV1Params{
		AccountID: req.AccountID, RuleID: req.AutomationID,
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	itens := make([]gen.AutomationRun, 0, len(runs))
	for _, r := range runs {
		run := gen.AutomationRun{
			ID:           r.ID,
			AutomationID: r.RuleID,
			Ok:           r.Ok,
			CreatedAt:    quandoContrato(r.CreatedAt),
		}
		if r.LeadLabel != "" {
			ll := r.LeadLabel
			run.LeadLabel = &ll
		}
		if r.Result != "" {
			res := r.Result
			run.Result = &res
		}
		itens = append(itens, run)
	}
	return gen.ListAutomationRuns200JSONResponse(gen.AutomationRunPage{
		Items: itens, Total: int64(len(itens)), Page: 1, PerPage: len(itens), HasNext: false,
	}), nil
}

// paraAutomacao traduz a regra do v1 para o contrato.
//
// O v1 guarda trigger_desc como texto e conditions/actions como jsonb. O
// contrato quer um TriggerConfig tipado e listas estruturadas — a lacuna 12.
// Aqui fazemos o melhor esforço: preservar o que dá para mapear e não quebrar
// no que não dá.
func paraAutomacao(r dbv1.AutomationRule) gen.Automation {
	a := gen.Automation{
		ID:          r.ID,
		Name:        r.Name,
		Active:      r.Active,
		ExecCount:   int64(r.ExecCount),
		TriggerType: triggerTypeDoContrato(r.TriggerType),
		CreatedAt:   quandoContrato(r.CreatedAt),
		Conditions:  []gen.AutomationCondition{},
		Actions:     []gen.AutomationAction{},
	}
	// conditions e actions: expostos como brutos por enquanto (o construtor
	// visual da fase 4 lê o formato tipado). Não falhar se o jsonb divergir.
	a.Conditions = condicoesDaRegra(r.Conditions)
	a.Actions = acoesDaRegra(r.Actions)
	// trigger_desc guarda o config tipado (corrige a lacuna 12: era JSON dentro
	// de string, com parse defensivo espalhado no frontend). Mas regra herdada do
	// v1 guarda TEXTO LIVRE aqui (ex.: "houve resposta"), não JSON — e o union do
	// TriggerConfig engole os bytes inválidos no Unmarshal e depois EXPLODE no
	// Marshal da resposta ("invalid character 'h' after top-level value"),
	// derrubando a lista de automações inteira. Só desserializa se for JSON de
	// verdade; texto legado fica como config vazio (o builder lida com isso).
	if json.Valid([]byte(r.TriggerDesc)) {
		_ = a.TriggerConfig.UnmarshalJSON([]byte(r.TriggerDesc))
	}
	return a
}
