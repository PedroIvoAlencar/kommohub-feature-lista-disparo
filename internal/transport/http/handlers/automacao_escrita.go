package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Escrita de automações. O trigger_config tipado do contrato é serializado no
// trigger_desc (texto) do schema; conditions e actions vão para os jsonb.

// CreateAutomation cria uma regra de automação.
func (s *Servidor) CreateAutomation(ctx context.Context, req gen.CreateAutomationRequestObject) (gen.CreateAutomationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o nome da automação.")
	}
	if err := validarGatilho(req.Body.TriggerType, req.Body.TriggerConfig); err != nil {
		return nil, err
	}
	if err := validarAcoes(req.Body.Actions); err != nil {
		return nil, err
	}
	if err := validarAntiDuplicata(req.Body.TriggerType, req.Body.Conditions, req.Body.Actions); err != nil {
		return nil, err
	}
	if err := validarRespostaPrivada(req.Body.Actions); err != nil {
		return nil, err
	}
	if err := validarComentario(req.Body.TriggerType, req.Body.Conditions, req.Body.Actions); err != nil {
		return nil, err
	}

	var r dbv1.AutomationRule
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		r, err = dbv1.New(tx).CriarAutomacaoV1(ctx, dbv1.CriarAutomacaoV1Params{
			AccountID:   req.AccountID,
			Name:        req.Body.Name,
			TriggerType: string(req.Body.TriggerType),
			TriggerDesc: gatilhoParaTexto(req.Body.TriggerConfig),
			Conditions:  condicoesParaJSON(req.Body.Conditions),
			Actions:     acoesParaJSON(req.Body.Actions),
			Active:      req.Body.Active == nil || *req.Body.Active,
		})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.CreateAutomation201JSONResponse(paraAutomacao(r)), nil
}

// UpdateAutomation substitui a regra inteira.
func (s *Servidor) UpdateAutomation(ctx context.Context, req gen.UpdateAutomationRequestObject) (gen.UpdateAutomationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Name == "" {
		return nil, transport.BadRequest("Informe o nome da automação.")
	}
	if err := validarGatilho(req.Body.TriggerType, req.Body.TriggerConfig); err != nil {
		return nil, err
	}
	if err := validarAcoes(req.Body.Actions); err != nil {
		return nil, err
	}
	if err := validarAntiDuplicata(req.Body.TriggerType, req.Body.Conditions, req.Body.Actions); err != nil {
		return nil, err
	}
	if err := validarRespostaPrivada(req.Body.Actions); err != nil {
		return nil, err
	}
	if err := validarComentario(req.Body.TriggerType, req.Body.Conditions, req.Body.Actions); err != nil {
		return nil, err
	}

	var r dbv1.AutomationRule
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		r, err = dbv1.New(tx).AtualizarAutomacaoV1(ctx, dbv1.AtualizarAutomacaoV1Params{
			ID:          req.AutomationID,
			AccountID:   req.AccountID,
			Name:        req.Body.Name,
			TriggerType: string(req.Body.TriggerType),
			TriggerDesc: gatilhoParaTexto(req.Body.TriggerConfig),
			Conditions:  condicoesParaJSON(req.Body.Conditions),
			Actions:     acoesParaJSON(req.Body.Actions),
			Active:      req.Body.Active == nil || *req.Body.Active,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Automação não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.UpdateAutomation200JSONResponse(paraAutomacao(r)), nil
}

// ToggleAutomation liga ou desliga uma regra.
func (s *Servidor) ToggleAutomation(ctx context.Context, req gen.ToggleAutomationRequestObject) (gen.ToggleAutomationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe a nova situação da regra.")
	}
	var r dbv1.AutomationRule
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		r, err = dbv1.New(tx).AlternarAutomacaoV1(ctx, dbv1.AlternarAutomacaoV1Params{
			ID: req.AutomationID, AccountID: req.AccountID, Active: req.Body.Active,
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, transport.NotFound("Automação não encontrada.")
	}
	if err != nil {
		return nil, transport.Interno(err)
	}
	return gen.ToggleAutomation200JSONResponse(paraAutomacao(r)), nil
}

// DeleteAutomation apaga uma regra.
func (s *Servidor) DeleteAutomation(ctx context.Context, req gen.DeleteAutomationRequestObject) (gen.DeleteAutomationResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	var linhas int64
	err := postgres.InTenantTx(ctx, s.pool, req.AccountID, func(tx pgx.Tx) error {
		var err error
		linhas, err = dbv1.New(tx).ExcluirAutomacaoV1(ctx, dbv1.ExcluirAutomacaoV1Params{ID: req.AutomationID, AccountID: req.AccountID})
		return err
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if linhas == 0 {
		return nil, transport.NotFound("Automação não encontrada.")
	}
	return gen.DeleteAutomation204Response{}, nil
}

// ---------------------------------------------------------------- auxiliares

// validarGatilho garante que o discriminator do config bate com o trigger_type
// da regra — o contrato repete o tipo nos dois lugares e não podem
// divergir — e que o prazo configurado faz sentido para o gatilho.
func validarGatilho(tipo gen.TriggerType, cfg gen.TriggerConfig) error {
	switch tipo {
	case gen.TriggerTypeSemResposta:
		if v, err := cfg.AsTriggerSemResposta(); err == nil && v.Espera != nil && v.Espera.Valor < 1 {
			return transport.BadRequest("O tempo sem resposta precisa ser de pelo menos 1 " + rotuloUnidade(v.Espera.Unidade) + ".")
		}
	case gen.TriggerTypePeriodico:
		if v, err := cfg.AsTriggerPeriodico(); err == nil && v.Intervalo != nil {
			if duracaoEmMinutos(*v.Intervalo) < intervaloMinimoPeriodico {
				return transport.BadRequest("O intervalo do gatilho periódico não pode ser menor que 5 minutos.")
			}
		}
	case gen.TriggerTypeAgendado:
		if v, err := cfg.AsTriggerAgendado(); err == nil && v.Deslocamento != nil && v.Deslocamento.Valor == 0 {
			return transport.BadRequest("Informe quanto tempo antes ou depois da âncora a regra deve disparar.")
		}
	case gen.TriggerTypeLeadAguardandoEquipe:
		v, err := cfg.AsTriggerLeadAguardandoEquipe()
		if err != nil || duracaoEmMinutos(v.Espera) < 1 {
			return transport.BadRequest("Informe quanto tempo o lead pode esperar a equipe — pelo menos 1 minuto.")
		}
	case gen.TriggerTypeMensagemRecebida, gen.TriggerTypeMensagemEnviada,
		gen.TriggerTypeLeadCriado, gen.TriggerTypeEtapaAlterada,
		gen.TriggerTypeResponderLead, gen.TriggerTypeComentarioInstagram:
		return nil
	default:
		return transport.BadRequest("Gatilho desconhecido.")
	}
	return nil
}

// O mínimo do contrato para o gatilho periódico, que coincide com a janela do
// tick: abaixo disso a regra dispararia em todo tick.
const intervaloMinimoPeriodico = 5

// Os limites do prazo de tarefa declarados no contrato, em minutos.
const (
	prazoMinimoDaTarefa = 5
	prazoMaximoDaTarefa = 129600 // 90 dias
)

// validarAcoes confere o que o contrato declara e ninguém verifica em tempo de
// execução — não há middleware validando o corpo contra o OpenAPI.
//
// Hoje só o prazo da tarefa: ele era uma lista de cinco opções na tela, todas
// dentro da faixa, e passou a ser um campo livre com unidade. Campo livre sem
// guarda vira tarefa vencendo em 57 anos, e o erro só aparece na agenda de
// alguém, meses depois.
func validarAcoes(acoes []gen.AutomationAction) error {
	for _, a := range acoes {
		v, err := a.AsActionCriarTarefa()
		if err != nil || v.DueInMinutes == nil {
			continue
		}
		if m := *v.DueInMinutes; m < prazoMinimoDaTarefa || m > prazoMaximoDaTarefa {
			return transport.BadRequest("O prazo da tarefa precisa ficar entre 5 minutos e 90 dias.")
		}
	}
	return nil
}

// validarComentario amarra ao gatilho de comentário o que só existe nele: a
// resposta privada precisa do comentário que a disparou, e a publicação
// comentada só é conhecida ali. Fora dele a regra nunca faria nada — e o
// operador só descobriria olhando o histórico de execuções.
func validarComentario(gatilho gen.TriggerType, condicoes []gen.AutomationCondition, acoes []gen.AutomationAction) error {
	if gatilho == gen.TriggerTypeComentarioInstagram {
		return nil
	}
	for _, c := range condicoes {
		if c.Field == gen.ConditionFieldPublicacao {
			return transport.BadRequest("A condição de publicação só vale no gatilho de comentário do Instagram.")
		}
	}
	for _, ac := range acoes {
		if tipo, err := ac.Discriminator(); err == nil && gen.ActionType(tipo) == gen.ActionTypeResponderComentarioNoDirect {
			return transport.BadRequest("A resposta privada ao comentário só funciona com o gatilho de comentário do Instagram.")
		}
	}
	return nil
}

// validarRespostaPrivada: o Direct mede a mensagem em BYTES, e a resposta
// privada é uma só por comentário — não dá para dividir em duas. O contrato
// conta caracteres; acento conta dobrado aqui, e é aqui que o texto longo
// demais precisa ser barrado, não na hora do comentário.
func validarRespostaPrivada(acoes []gen.AutomationAction) error {
	for _, ac := range acoes {
		a, err := ac.AsActionResponderComentarioNoDirect()
		if err != nil || a.Type != gen.ActionResponderComentarioNoDirectTypeResponderComentarioNoDirect {
			continue
		}
		if len(a.Text) > conversation.LimiteDeTextoInstagram {
			return transport.BadRequest(fmt.Sprintf("A resposta privada passa do limite do Instagram: %d bytes, e cabem %d (letra acentuada ocupa dois). Encurte o texto.",
				len(a.Text), conversation.LimiteDeTextoInstagram))
		}
	}
	return nil
}

// validarAntiDuplicata barra a configuração que causou o incidente de 25/08:
// regra de gatilho de TEMPO (sem_resposta/periodico/agendado) com ação que
// fala com o lead ou move card, e NENHUMA condição. Sem condição ela varre a
// base inteira — foi assim que 496 cards foram arrastados de qualquer etapa e
// cada movimento acordou o salesbot do Kommo, que respondeu, e cada resposta
// virou card duplicado. A regra continua possível; o que ela não pode mais é
// nascer sem dizer QUEM deve atingir.
func validarAntiDuplicata(gatilho gen.TriggerType, condicoes []gen.AutomationCondition, acoes []gen.AutomationAction) error {
	deTempo := gatilho == gen.TriggerTypeSemResposta || gatilho == gen.TriggerTypePeriodico ||
		gatilho == gen.TriggerTypeAgendado || gatilho == gen.TriggerTypeLeadAguardandoEquipe
	if !deTempo || len(condicoes) > 0 {
		return nil
	}
	for _, ac := range acoes {
		tipo, err := ac.Discriminator()
		if err != nil {
			continue
		}
		switch gen.ActionType(tipo) {
		case gen.ActionTypeEnviarMensagem, gen.ActionTypeEnviarMensagemIa, gen.ActionTypeMoverCard, gen.ActionTypeIniciarCadencia:
			return transport.BadRequest("Regra de tempo que envia mensagem, move card ou inicia cadência precisa de ao menos uma condição (ex.: a etapa do funil). Sem condição ela atinge TODOS os leads da conta a cada janela — foi o que arrastou 496 cards em 25/08.")
		}
	}
	return nil
}

// gatilhoParaTexto serializa o config tipado para o trigger_desc do schema,
// depois de reescrever o campo numérico antigo a partir da unidade escolhida.
//
// Os dois campos convivem gravados porque o `trigger_desc` é lido por mais de um
// leitor: o tick da v2 prefere a duração, mas o acervo da v1 — e o próprio v1,
// enquanto contas não migradas existirem — só conhece `hours`,
// `interval_minutes` e `offset_minutes`. Escrever os dois é o que permite ligar a
// unidade sem tocar em nenhuma regra já gravada.
func gatilhoParaTexto(cfg gen.TriggerConfig) string {
	cfg = espelharPrazoDoGatilho(cfg)
	b, err := cfg.MarshalJSON()
	if err != nil || len(b) == 0 || string(b) == "null" {
		return ""
	}
	return string(b)
}

// espelharPrazoDoGatilho recalcula o campo numérico legado a partir da duração.
// Config sem duração passa intacto — é o caminho de quem edita uma regra antiga
// sem mexer no prazo.
//
// O tipo vem do discriminador, não do As…: a união aceita qualquer JSON, e o
// lead_aguardando_equipe — que também tem `espera` — saía regravado como
// sem_resposta, com o tick pulando a regra por divergência de tipo.
func espelharPrazoDoGatilho(cfg gen.TriggerConfig) gen.TriggerConfig {
	tipo, _ := cfg.Discriminator()
	eh := func(t gen.TriggerType) bool { return tipo == "" || tipo == string(t) }
	if v, err := cfg.AsTriggerSemResposta(); err == nil && eh(gen.TriggerTypeSemResposta) && v.Espera != nil {
		v.Hours = duracaoEmHorasInteiras(*v.Espera)
		if err := cfg.FromTriggerSemResposta(v); err == nil {
			return cfg
		}
	}
	if v, err := cfg.AsTriggerPeriodico(); err == nil && eh(gen.TriggerTypePeriodico) && v.Intervalo != nil {
		v.IntervalMinutes = duracaoEmMinutos(*v.Intervalo)
		if err := cfg.FromTriggerPeriodico(v); err == nil {
			return cfg
		}
	}
	if v, err := cfg.AsTriggerAgendado(); err == nil && eh(gen.TriggerTypeAgendado) && v.Deslocamento != nil {
		v.OffsetMinutes = duracaoEmMinutos(*v.Deslocamento)
		if err := cfg.FromTriggerAgendado(v); err == nil {
			return cfg
		}
	}
	return cfg
}

func condicoesParaJSON(cs []gen.AutomationCondition) json.RawMessage {
	if len(cs) == 0 {
		return json.RawMessage("[]")
	}
	b, err := json.Marshal(cs)
	if err != nil {
		return json.RawMessage("[]")
	}
	return b
}

func acoesParaJSON(as []gen.AutomationAction) json.RawMessage {
	if len(as) == 0 {
		return json.RawMessage("[]")
	}
	b, err := json.Marshal(as)
	if err != nil {
		return json.RawMessage("[]")
	}
	return b
}
