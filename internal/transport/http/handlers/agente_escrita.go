package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Escrita do agente: configuração, ferramentas e versões do prompt.

// UpdateAgent edita a configuração do agente (parcial). Dias úteis não têm
// coluna no v1 (lacuna 7) e são ignorados na gravação.
func (s *Servidor) UpdateAgent(ctx context.Context, req gen.UpdateAgentRequestObject) (gen.UpdateAgentResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que muda no agente.")
	}
	if err := s.conferirTrocaDeModelo(ctx, req.AccountID, req.Body.Model); err != nil {
		return nil, err
	}

	params := dbv1.AtualizarAgenteV1Params{
		AccountID:     req.AccountID,
		Model:         req.Body.Model,
		SystemPrompt:  req.Body.SystemPrompt,
		BusinessStart: req.Body.BusinessStart,
		BusinessEnd:   req.Body.BusinessEnd,
		Timezone:      req.Body.Timezone,
		Active:        req.Body.Active,
		OptOutWords:   req.Body.OptOutWords,
		// nil = campo omitido (não mexe); [] enviado = limpar a restrição. Mesma
		// convenção do allowed_stages de UpdateAgentTool, só que fail-open: aqui
		// vazio significa "atende em qualquer etapa", não "ferramenta desligada".
		AllowedStages:   req.Body.AllowedStages,
		DebounceSeconds: int32Opt(req.Body.DebounceSeconds),
		MaxToolCalls:    int32Opt(req.Body.MaxToolCalls),
		// Omitido preserva: quem não conhece a opção não a desliga sem querer.
		ResponderForaDoHorario: req.Body.ResponderForaDoHorario,
		MaxTokensResposta:      int32Opt(req.Body.MaxTokensResposta),
		IgnorarFalaAutomatica:  req.Body.IgnorarFalaAutomatica,
	}
	if req.Body.RitmoResposta != nil {
		r := string(*req.Body.RitmoResposta)
		params.RitmoResposta = &r
	}
	if req.Body.Temperature != nil {
		t := float32(*req.Body.Temperature)
		params.Temperature = &t
	}

	var a dbv1.AiAgent
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		q := dbv1.New(tx)
		// Sem a linha, o UPDATE não acha o que mexer e a tela some com um 500 na
		// hora de salvar. Garantir aqui torna o primeiro save o criador dela.
		if _, err = q.GarantirAgenteV1(ctx, req.AccountID); err != nil {
			return err
		}
		a, err = q.AtualizarAgenteV1(ctx, params)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Agente não configurado para esta conta.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateAgent200JSONResponse(paraAgenteV1(a)), nil
}

// conferirTrocaDeModelo barra a troca para um modelo da DeepSeek quando não há
// chave que resolva: gravar seria deixar o agente mudo em silêncio, e o
// operador só descobriria quando um lead reclamasse.
//
// Só na TROCA. A tela manda o modelo em todo "Salvar" — conferir sempre
// impediria de salvar o prompt de uma conta que já está na DeepSeek e perdeu
// a chave, justamente quando ela mais precisa mexer.
func (s *Servidor) conferirTrocaDeModelo(ctx context.Context, contaID uuid.UUID, novo *string) error {
	if novo == nil || agent.ProvedorDoModelo(*novo) == agent.ProvedorOpenAI {
		return nil
	}
	if atual, err := s.q().BuscarAgenteV1(ctx, contaID); err == nil && atual.Model == *novo {
		return nil
	}
	return s.modeloUsavel(ctx, contaID, *novo)
}

// modeloUsavel diz se a conta tem o que um modelo fora da OpenAI precisa: a
// chave da DeepSeek; ou, no Hermes, a instalação com o Hermes, a integração
// ligada na conta e uma chave. O erro já é a resposta HTTP, com o caminho.
func (s *Servidor) modeloUsavel(ctx context.Context, contaID uuid.UUID, modelo string) error {
	switch agent.ProvedorDoModelo(modelo) {
	case agent.ProvedorDeepSeek:
		_, _, err := s.chaveDeepSeek(ctx, contaID)
		switch {
		case errors.Is(err, agent.ErrSemChave):
			return transport.Conflict("deepseek_key_missing",
				"Configure a chave da DeepSeek desta conta em Configurações › Inteligência artificial antes de escolher um modelo da DeepSeek.")
		case err != nil:
			return transport.Interno(err)
		}
	case agent.ProvedorHermes:
		if s.novoLLMHermes == nil {
			return transport.Conflict("hermes_unavailable", "O Hermes não está disponível nesta instalação. Escolha um modelo da OpenAI ou da DeepSeek.")
		}
		ligada, err := s.q().IntegracaoAtivaV1(ctx, dbv1.IntegracaoAtivaV1Params{AccountID: contaID, Integracao: slugHermes})
		if err != nil {
			return transport.Interno(err)
		}
		if !ligada {
			return transport.Conflict("hermes_not_enabled", "Ligue o Hermes em Integrações antes de escolher um modelo dele.")
		}
		_, _, err = s.chaveHermes(ctx, contaID)
		switch {
		case errors.Is(err, agent.ErrSemChave):
			return transport.Conflict("hermes_key_missing", "Cole a chave do Hermes em Integrações › Hermes antes de escolher um modelo dele.")
		case err != nil:
			return transport.Interno(err)
		}
	}
	return nil
}

// UpdateAgentTool liga/desliga uma ferramenta ou muda sua descrição. As
// ferramentas moram no jsonb ai_agents.tools; regravamos o conjunto inteiro
// com a alteração aplicada.
func (s *Servidor) UpdateAgentTool(ctx context.Context, req gen.UpdateAgentToolRequestObject) (gen.UpdateAgentToolResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o que muda na ferramenta.")
	}
	a, err := s.q().BuscarAgenteV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.NotFound("Agente não configurado para esta conta.")
	}

	// Parte do catálogo atual (default quando o jsonb está vazio) e aplica a
	// mudança na ferramenta pedida.
	ferramentas := ferramentasDoAgente(a.Tools)
	var alvo *gen.AgentTool
	for i := range ferramentas {
		if ferramentas[i].Name == req.ToolName {
			alvo = &ferramentas[i]
			break
		}
	}
	if alvo == nil {
		return nil, transport.NotFound("Ferramenta não encontrada.")
	}
	if req.Body.Enabled != nil {
		alvo.Enabled = *req.Body.Enabled
	}
	if req.Body.Description != nil {
		alvo.Description = *req.Body.Description
		// O contrato promete: descrição vazia restaura a de fábrica.
		if strings.TrimSpace(alvo.Description) == "" {
			alvo.Description = alvo.DefaultDescription
		}
	}
	if req.Body.AllowedStages != nil {
		// A lista de etapas (com observação) em que a IA pode mover o card. Só faz
		// sentido para mover_card; noutras tools guardar não atrapalha. nil = campo
		// omitido (não mexe); [] enviado = limpar (a IA para de mover).
		alvo.AllowedStages = req.Body.AllowedStages
	}

	var salvo dbv1.AiAgent
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		q := dbv1.New(tx)
		if _, err = q.GarantirAgenteV1(ctx, req.AccountID); err != nil {
			return err
		}
		salvo, err = q.SalvarToolsAgenteV1(ctx, dbv1.SalvarToolsAgenteV1Params{
			AccountID: req.AccountID, Tools: ferramentasParaJSON(ferramentas),
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	// Devolve a ferramenta já relida do que foi salvo.
	for _, f := range ferramentasDoAgente(salvo.Tools) {
		if f.Name == req.ToolName {
			return gen.UpdateAgentTool200JSONResponse(f), nil
		}
	}
	return gen.UpdateAgentTool200JSONResponse(*alvo), nil
}

// CreateAgentVersion salva o prompt atual como uma nova versão e passa a usá-la.
func (s *Servidor) CreateAgentVersion(ctx context.Context, req gen.CreateAgentVersionRequestObject) (gen.CreateAgentVersionResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Body == "" {
		return nil, transport.BadRequest("Informe o texto do prompt.")
	}

	total, _ := s.q().ContarVersoesAgenteV1(ctx, req.AccountID)
	nomeVersao := fmt.Sprintf("v%d", total+1)

	var v dbv1.AgentPromptVersion
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		q := dbv1.New(tx)
		var err error
		if _, err = q.GarantirAgenteV1(ctx, req.AccountID); err != nil {
			return err
		}
		v, err = q.CriarVersaoAgenteV1(ctx, dbv1.CriarVersaoAgenteV1Params{
			AccountID: req.AccountID, Version: nomeVersao,
			Note: deref(req.Body.Note), Body: req.Body.Body, Author: claims.Email,
		})
		if err != nil {
			return err
		}
		// A nova versão passa a ser a corrente.
		_, err = q.DefinirPromptAtualV1(ctx, dbv1.DefinirPromptAtualV1Params{
			AccountID: req.AccountID, SystemPrompt: req.Body.Body, CurrentVersion: nomeVersao,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateAgentVersion201JSONResponse(paraVersaoV1(v, int(total)+1)), nil
}

// RestoreAgentVersion volta o prompt do agente para o de uma versão anterior.
func (s *Servidor) RestoreAgentVersion(ctx context.Context, req gen.RestoreAgentVersionRequestObject) (gen.RestoreAgentVersionResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	v, err := s.q().BuscarVersaoAgenteV1(ctx, dbv1.BuscarVersaoAgenteV1Params{ID: req.VersionID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.NotFound("Versão não encontrada.")
	}

	var a dbv1.AiAgent
	err = postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		a, err = dbv1.New(tx).DefinirPromptAtualV1(ctx, dbv1.DefinirPromptAtualV1Params{
			AccountID: req.AccountID, SystemPrompt: v.Body, CurrentVersion: v.Version,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.RestoreAgentVersion200JSONResponse(paraAgenteV1(a)), nil
}

// ---------------------------------------------------------------- auxiliares

// paraVersaoV1 mapeia uma versão do prompt. numero é a ordem derivada (o v1
// guarda a versão como texto).
func paraVersaoV1(v dbv1.AgentPromptVersion, numero int) gen.AgentVersion {
	av := gen.AgentVersion{
		ID:        v.ID,
		Version:   numero,
		Body:      v.Body,
		CreatedAt: quandoContrato(v.CreatedAt),
	}
	if v.Note != "" {
		n := v.Note
		av.Note = &n
	}
	if v.Author != "" {
		a := v.Author
		av.AuthorName = &a
	}
	return av
}

// ferramentasParaJSON serializa o conjunto de ferramentas no formato que o
// leitor (ferramentasDoAgente) entende.
func ferramentasParaJSON(fs []gen.AgentTool) json.RawMessage {
	type toolV1 struct {
		Name        string                  `json:"name"`
		Label       string                  `json:"label"`
		Description string                  `json:"description"`
		Enabled     bool                    `json:"enabled"`
		Writes      bool                    `json:"writes"`
		Etapas      []gen.AgentAllowedStage `json:"allowed_stages,omitempty"`
	}
	out := make([]toolV1, 0, len(fs))
	for _, f := range fs {
		out = append(out, toolV1{
			Name: f.Name, Label: f.Label, Description: f.Description,
			Enabled: f.Enabled, Writes: f.Writes, Etapas: f.AllowedStages,
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage("[]")
	}
	return b
}

func int32Opt(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := i32(*v)
	return &n
}
