package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// O tick das automações dá vida aos três gatilhos de tempo — sem_resposta,
// periodico e agendado — que não têm um evento externo para dispará-los. Roda a
// cada N minutos (a "janela") e cada regra dispara para as conversas cujo
// MOMENTO de disparo caiu na última janela: deduplicação stateless, sem coluna
// nova no schema. A rede de segurança contra sobreposição de janelas (o
// agendador não é exato) é ContarRunsRecentesV1.

// cfgGatilhoTick é o config tipado que o builder grava em trigger_desc,
// enxergado só pelos campos que o tick usa.
type cfgGatilhoTick struct {
	TriggerType     string `json:"trigger_type"`
	Hours           int    `json:"hours"`
	IntervalMinutes int    `json:"interval_minutes"`
	OffsetMinutes   int    `json:"offset_minutes"`

	// A unidade escolhida por quem montou a regra. Ausente no acervo da v1, que
	// só tem os três campos numéricos acima — daí o par de leitores abaixo.
	Espera       *gen.Duracao `json:"espera"`
	Intervalo    *gen.Duracao `json:"intervalo"`
	Deslocamento *gen.Duracao `json:"deslocamento"`

	AnchorType        string     `json:"anchor_type"`
	AnchorFieldID     *uuid.UUID `json:"anchor_field_id"`
	BusinessHoursOnly bool       `json:"business_hours_only"`
}

// espera devolve o prazo do gatilho sem_resposta: a duração com unidade quando a
// regra tem uma, o campo antigo em horas quando é do acervo.
func (c cfgGatilhoTick) espera() gen.Duracao {
	if c.Espera != nil {
		return *c.Espera
	}
	return duracaoDeHoras(c.Hours)
}

// intervalo devolve o período do gatilho periódico.
func (c cfgGatilhoTick) intervalo() gen.Duracao {
	if c.Intervalo != nil {
		return *c.Intervalo
	}
	return duracaoDeMinutos(c.IntervalMinutes)
}

// deslocamento devolve o offset do gatilho agendado, onde o sinal é
// significativo: negativo dispara antes da âncora.
func (c cfgGatilhoTick) deslocamento() gen.Duracao {
	if c.Deslocamento != nil {
		return *c.Deslocamento
	}
	return duracaoDeMinutos(c.OffsetMinutes)
}

// RodarTickAutomacoes avalia os gatilhos de tempo de UMA conta. Devolve quantas
// regras×conversas dispararam.
func (s *Servidor) RodarTickAutomacoes(ctx context.Context, contaID uuid.UUID, agora time.Time, janela time.Duration) (int, error) {
	regras, err := s.q().ListarAutomacoesV1(ctx, contaID)
	if err != nil {
		return 0, err
	}

	// O expediente (business_hours_only) é o do agente da conta; sem agente
	// configurado, não há expediente que valha — considera sempre dentro.
	inicioExp, fimExp, fuso := "", "", ""
	if agente, err := s.q().BuscarAgenteV1(ctx, contaID); err == nil {
		inicioExp, fimExp, fuso = agente.BusinessStart, agente.BusinessEnd, agente.Timezone
	}

	var kc account.KommoClient
	kcTentado := false
	kommo := func() account.KommoClient {
		if !kcTentado {
			kcTentado = true
			if c, err := s.clienteKommo(ctx, contaID); err == nil {
				kc = c
			}
		}
		return kc
	}

	disparos := 0
	for _, r := range regras {
		if !r.Active {
			continue
		}
		var cfg cfgGatilhoTick
		if r.TriggerDesc != "" {
			_ = json.Unmarshal([]byte(r.TriggerDesc), &cfg)
		}
		if cfg.TriggerType == "" {
			cfg.TriggerType = r.TriggerType
		}
		if cfg.TriggerType != r.TriggerType {
			continue // trigger_desc de outra época: não confiar
		}

		if cfg.BusinessHoursOnly && fuso != "" && !dentroDoHorario(inicioExp, fimExp, fuso, agora) {
			continue
		}

		// A recência que barra o re-disparo: 2×janela cobre a sobreposição do
		// agendador; para o PERIODICO o freio é o próprio intervalo — sem isso,
		// uma regra de 60min com ação de envio mandava mensagem ao mesmo lead a
		// cada rodada aprovada, para sempre (a classe das 499 execuções da
		// "reativação", por outro gatilho).
		recencia := 2 * janela
		if gen.TriggerType(r.TriggerType) == gen.TriggerTypePeriodico {
			if iv := time.Duration(duracaoEmMinutos(cfg.intervalo())) * time.Minute; iv > recencia {
				recencia = iv
			}
		}

		convs, horasSemResposta := s.conversasDaJanela(ctx, contaID, r.TriggerType, cfg, agora, janela)
		for _, conv := range convs {
			// Humano no volante ou lead em pausa: gatilho de TEMPO não fala por
			// cima nem mexe no card dele. (Gatilhos de EVENTO continuam caso a
			// caso — notificar a equipe sobre a fala de um humano é um deles.)
			// A exceção é o lead_aguardando_equipe, que existe justamente para
			// a conversa com a equipe — a consulta dele já exige human e barra
			// a pausa.
			aguardandoEquipe := gen.TriggerType(r.TriggerType) == gen.TriggerTypeLeadAguardandoEquipe
			if conv.Paused || (conv.Human && !aguardandoEquipe) {
				continue
			}
			// Sobreposição de janelas: se a regra acabou de rodar para esta
			// CONVERSA, este tick não repete. A identidade é o id da conversa
			// (livro-razão) — lead_label é nome livre, e dois leads de mesmo
			// nome se atropelavam. Sem o razão (instalação sem -ddl), vale a
			// guarda antiga por nome.
			if n, err := s.q().ContarDisparosRecentesDaRegraV1(ctx, dbv1.ContarDisparosRecentesDaRegraV1Params{
				AccountID: contaID, RuleID: pgUUID(r.ID), ConversationID: conv.ID,
				Desde: pgTimestamptz(agora.Add(-recencia)),
			}); err == nil {
				if n > 0 {
					continue
				}
			} else if n, err := s.q().ContarRunsRecentesV1(ctx, dbv1.ContarRunsRecentesV1Params{
				AccountID: contaID, RuleID: r.ID, LeadLabel: conv.Name,
				Desde: pgTimestamptz(agora.Add(-recencia)),
			}); err == nil && n > 0 {
				continue
			}

			// As condições da regra continuam valendo — a janela decide QUANDO,
			// as condições decidem SE.
			ctxAuto := s.montarContextoAutomacao(ctx, contaID, conv, contextoEvento{
				HorasSemResposta: horasSemResposta(conv),
			})
			conds := condicoesDaRegra(r.Conditions)
			if !avaliarCondicoes(conds, ctxAuto) {
				continue
			}

			s.dispararRegra(ctx, contaID, conv, kommo(), r)
			disparos++
		}
	}
	return disparos, nil
}

// conversasDaJanela resolve, por tipo de gatilho, quais conversas têm o momento
// de disparo dentro da última janela. Devolve também a função que calcula as
// horas sem resposta (zero para os outros gatilhos).
func (s *Servidor) conversasDaJanela(ctx context.Context, contaID uuid.UUID, tipo string, cfg cfgGatilhoTick, agora time.Time, janela time.Duration) ([]dbv1.Conversation, func(dbv1.Conversation) float64) {
	semHoras := func(dbv1.Conversation) float64 { return 0 }

	switch gen.TriggerType(tipo) {
	case gen.TriggerTypeSemResposta:
		espera := cfg.espera()
		if duracaoEmMinutos(espera) < 1 {
			return nil, semHoras
		}
		de, ate := janelaSemResposta(agora, espera, janela)
		linhas, err := s.q().ListarConversasSemRespostaV1(ctx, dbv1.ListarConversasSemRespostaV1Params{
			AccountID: contaID, De: pgTimestamptz(de), Ate: pgTimestamptz(ate),
		})
		if err != nil {
			s.log.WarnContext(ctx, "tick sem_resposta falhou na busca", "conta", contaID, "err", err)
			return nil, semHoras
		}
		convs := make([]dbv1.Conversation, 0, len(linhas))
		respondidoEm := make(map[uuid.UUID]time.Time, len(linhas))
		for _, l := range linhas {
			// A conversa inteira, não uma cópia campo a campo: a cópia perdia
			// toda coluna nova — o canal, por último — sem ninguém notar.
			respondidoEm[l.Conversation.ID] = l.RespondidoEm
			convs = append(convs, l.Conversation)
		}
		// A condição "horas sem resposta" mede da MESMA âncora da janela — a
		// nossa resposta à última fala do lead. Medindo de last_message_at, as
		// duas âncoras discordavam dentro do mesmo disparo: a janela selecionava
		// e a condição reprovava, e a regra nunca rodava, sem dizer por quê.
		return convs, func(c dbv1.Conversation) float64 {
			return agora.Sub(respondidoEm[c.ID]).Hours()
		}

	case gen.TriggerTypeLeadAguardandoEquipe:
		espera := cfg.espera()
		if duracaoEmMinutos(espera) < 1 {
			return nil, semHoras
		}
		// O prazo é contado da fala do lead e vence nesta janela: espera que
		// venceu antes não volta, e ligar a regra não acorda a fila antiga.
		de, ate := janelaSemResposta(agora, espera, janela)
		linhas, err := s.q().ListarConversasComLeadAguardandoEquipeV1(ctx, dbv1.ListarConversasComLeadAguardandoEquipeV1Params{
			AccountID: contaID, De: pgTimestamptz(de), Ate: pgTimestamptz(ate),
		})
		if err != nil {
			s.log.WarnContext(ctx, "tick lead_aguardando_equipe falhou na busca", "conta", contaID, "err", err)
			return nil, semHoras
		}
		convs := make([]dbv1.Conversation, 0, len(linhas))
		for _, l := range linhas {
			fala := l.UltimaFala
			if strings.TrimSpace(fala) == "" {
				fala = l.UltimaTranscricao
			}
			if ehFalaDeEncerramento(fala, l.UltimoTipo) {
				continue // "ok", "obrigada": não há o que a IA responder
			}
			convs = append(convs, l.Conversation)
		}
		return convs, semHoras

	case gen.TriggerTypePeriodico:
		if !peridicoDispara(agora, duracaoEmMinutos(cfg.intervalo()), janela) {
			return nil, semHoras
		}
		var todas []dbv1.Conversation
		cursor := uuid.Nil
		for {
			lote, err := s.q().ListarConversasDaContaV1(ctx, dbv1.ListarConversasDaContaV1Params{
				AccountID: contaID, Apos: cursor, Lim: loteVarredura,
			})
			if err != nil || len(lote) == 0 {
				break
			}
			todas = append(todas, lote...)
			cursor = lote[len(lote)-1].ID
			if len(lote) < loteVarredura {
				break
			}
		}
		return todas, semHoras

	case gen.TriggerTypeAgendado:
		if cfg.AnchorType == string(gen.AnchorTypeField) {
			// Âncora em campo do card exige ler o valor no Kommo por conversa —
			// entra quando houver espelho local de campos. Silêncio seria bug;
			// log é o contrato honesto.
			s.log.WarnContext(ctx, "gatilho agendado com âncora em campo ainda não é suportado pelo tick", "conta", contaID)
			return nil, semHoras
		}
		de, ate := janelaAgendado(agora, cfg.deslocamento(), janela)
		convs, err := s.q().ListarConversasCriadasEntreV1(ctx, dbv1.ListarConversasCriadasEntreV1Params{
			AccountID: contaID, De: pgTimestamptz(de), Ate: pgTimestamptz(ate),
		})
		if err != nil {
			s.log.WarnContext(ctx, "tick agendado falhou na busca", "conta", contaID, "err", err)
			return nil, semHoras
		}
		return convs, semHoras

	default:
		return nil, semHoras
	}
}

// RodarTickAutomacoesDeTodasAsContas varre as contas (job de plataforma,
// cross-tenant de propósito) e roda o tick de cada uma.
func (s *Servidor) RodarTickAutomacoesDeTodasAsContas(ctx context.Context, agora time.Time, janela time.Duration) (disparos, contas int, err error) {
	todas, err := s.q().ListarTodasAsContasV1(ctx)
	if err != nil {
		return 0, 0, err
	}

	// As reivindicações de turno são tabela de trabalho, não de histórico: o que
	// tem mais de um dia não guarda nada de útil e só faz a tabela crescer.
	if n, e := s.q().LimparReivindicacoesV1(ctx); e != nil {
		s.log.WarnContext(ctx, "não limpei as reivindicações de turno antigas", "err", e)
	} else if n > 0 {
		s.log.InfoContext(ctx, "reivindicações de turno antigas removidas", "linhas", n)
	}
	// O razão anti-duplicata segue a mesma regra: tabela de trabalho, não de
	// histórico. Falha aberta — pode nem existir ainda.
	if n, e := s.q().LimparDisparosAntigosV1(ctx); e == nil && n > 0 {
		s.log.InfoContext(ctx, "disparos antigos removidos do razão anti-duplicata", "linhas", n)
	}

	for _, c := range todas {
		n, e := s.RodarTickAutomacoes(ctx, c.ID, agora, janela)
		if e != nil {
			s.log.WarnContext(ctx, "tick de automações da conta falhou", "conta", c.ID, "err", e)
			continue
		}
		disparos += n
		contas++
	}
	return disparos, contas, nil
}

// ---------------------------------------------------------------- janelas

// janelaSemResposta: a conversa cruzou o prazo de silêncio dentro do último tick
// quando last_message_at ∈ [agora-prazo-janela, agora-prazo).
//
// O prazo é subtraído pelo calendário: "1 mês sem responder" em 31 de março olha
// para 28 de fevereiro, e não para 60 dias divididos por dois.
func janelaSemResposta(agora time.Time, espera gen.Duracao, janela time.Duration) (de, ate time.Time) {
	ate = aplicarDuracao(agora, inverterDuracao(espera))
	return ate.Add(-janela), ate
}

// janelaAgendado: âncora+deslocamento ∈ [agora-janela, agora)  ⇔
// created_at ∈ [agora-janela-deslocamento, agora-deslocamento). Deslocamento
// negativo (antes da âncora) cai na mesma álgebra, agora com a subtração andando
// no calendário.
func janelaAgendado(agora time.Time, deslocamento gen.Duracao, janela time.Duration) (de, ate time.Time) {
	ate = aplicarDuracao(agora, inverterDuracao(deslocamento))
	return ate.Add(-janela), ate
}

// peridicoDispara alinha o lote ao relógio global: o intervalo de N minutos
// dispara no tick cujo instante cruza o múltiplo de N. Intervalo menor que a
// janela dispararia sempre; o mínimo do contrato (5) coincide com a janela.
func peridicoDispara(agora time.Time, intervaloMin int, janela time.Duration) bool {
	if intervaloMin < 5 {
		intervaloMin = 5
	}
	minutos := agora.Unix() / 60
	return minutos%int64(intervaloMin) < int64(janela/time.Minute)
}
