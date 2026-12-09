package handlers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// RunFollowupTick processa as inscrições vencidas de uma conta: põe o próximo
// passo de cada cadência na fila do número (que o envia no ritmo dele), avança
// o cursor e conclui quem chegou ao fim. É o método do contrato — autoriza e embrulha; o trabalho é de
// RodarTickCadencia.
func (s *Servidor) RunFollowupTick(ctx context.Context, req gen.RunFollowupTickRequestObject) (gen.RunFollowupTickResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	r, err := s.RodarTickCadencia(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	return gen.RunFollowupTick200JSONResponse(r), nil
}

// RodarTickCadencia é o núcleo do tick de uma conta. Reusado pelo worker
// (cadencia:tick, via RodarTickDeTodasAsContas).
//
// É idempotente no espírito da regra do worker: só toca inscrições cujo
// next_run_at já passou, e cada envio empurra o next_run_at para frente —
// reexecutar não reenvia o mesmo passo.
func (s *Servidor) RodarTickCadencia(ctx context.Context, contaID uuid.UUID) (gen.FollowupTickResponse, error) {
	vencidas, err := s.q().ListarInscricoesVencidasV1(ctx, contaID)
	if err != nil {
		return gen.FollowupTickResponse{}, transport.Interno(err)
	}
	if len(vencidas) == 0 {
		return gen.FollowupTickResponse{}, nil
	}

	// Horário comercial: as cadências que respeitam expediente usam a janela do
	// agente. Lê uma vez.
	dentroDoExpediente := s.avaliadorDeExpediente(ctx, contaID)

	// Cache dos passos por cadência — várias inscrições compartilham a cadência.
	passosDe := map[uuid.UUID][]dbv1.FollowupStep{}
	carregarPassos := func(cadencia uuid.UUID) []dbv1.FollowupStep {
		if p, ok := passosDe[cadencia]; ok {
			return p
		}
		p, _ := s.q().ListarPassosCadenciaV1(ctx, cadencia)
		passosDe[cadencia] = p
		return p
	}

	// As credenciais da CONTA são o piso: dizem se há WhatsApp configurado.
	// Cada envio, porém, sai pelo número da conversa daquela inscrição — o
	// passo da cadência chega ao lead pelo mesmo número em que a conversa
	// começou, não pelo principal da conta.
	_, credErr := s.credenciaisWhatsApp(ctx, contaID)

	var enviados, pulados, encerrados int
	for _, insc := range vencidas {
		// A cadência existe para quem sumiu. Se o lead voltou a escrever, o
		// próximo passo ("ainda tem interesse?") fala por cima da conversa que
		// recomeçou. Vem antes do expediente e do canal: mesmo sem poder
		// enviar agora, a inscrição já não tem razão de existir.
		if insc.StopOnReply && insc.LeadRespondeu {
			if s.pararInscricao(ctx, contaID, insc.ID, "replied") {
				_ = s.q().IncrementarRespondidosCadenciaV1(ctx, dbv1.IncrementarRespondidosCadenciaV1Params{ID: insc.CadenceID, AccountID: contaID})
			}
			encerrados++
			continue
		}
		if insc.BusinessHoursOnly && !dentroDoExpediente(time.Now()) {
			pulados++
			continue
		}

		passos := carregarPassos(insc.CadenceID)
		idx := int(insc.NextStep)
		if idx >= len(passos) {
			// Já passou do último passo: conclui e segue.
			_ = s.q().ConcluirEnrollmentV1(ctx, dbv1.ConcluirEnrollmentV1Params{ID: insc.ID, AccountID: contaID})
			encerrados++
			continue
		}

		// A inscrição guarda o id da conversa como pgtype.UUID; sem ele válido
		// não há por qual número mandar.
		if !insc.ConversationID.Valid {
			pulados++
			continue
		}
		// Handoff e opt-out PARAM a cadência: humano assumiu ou o lead pediu
		// pausa — mandar passo automático é falar por cima de quem está
		// atendendo (ou de quem pediu silêncio). Encerra em vez de pular: a
		// inscrição não deve acordar sozinha quando a conversa for devolvida.
		conv, err := s.q().BuscarConversaV1(ctx, dbv1.BuscarConversaV1Params{ID: insc.ConversationID.Bytes, AccountID: contaID})
		if err != nil {
			pulados++
			continue
		}
		// Sem destino, ou sem o WhatsApp da conta configurado (a conversa do
		// Instagram não depende dele), não dá para enviar: pula sem avançar,
		// para tentar de novo quando o canal voltar.
		if semDestino(conv) != nil || canalDaConversa(conv) == janela.WhatsApp && credErr != nil {
			pulados++
			continue
		}
		if conv.Paused || conv.Human {
			_ = s.q().ConcluirEnrollmentV1(ctx, dbv1.ConcluirEnrollmentV1Params{ID: insc.ID, AccountID: contaID})
			encerrados++
			continue
		}
		// A etapa de partida é marcada no primeiro passo, não na inscrição: a
		// mesma regra costuma inscrever e mover o card logo em seguida
		// (iniciar_cadencia + mover_card), e marcada antes a cadência pararia
		// por uma mudança que veio junto com ela.
		etapa := etapaDaInscricao(conv)
		if insc.StartStage == "" {
			_ = s.q().MarcarEtapaDePartidaV1(ctx, dbv1.MarcarEtapaDePartidaV1Params{ID: insc.ID, AccountID: contaID, StartStage: etapa})
		} else if insc.StopOnStage && etapa != insc.StartStage {
			s.pararInscricao(ctx, contaID, insc.ID, "stage_changed")
			encerrados++
			continue
		}
		// Cooldown global de fala automática: se uma REGRA acabou de mandar
		// mensagem nesta conversa, o passo espera o próximo tick — cadência e
		// automação não podem metralhar o mesmo lead em sequência. Pula SEM
		// avançar: o passo sai quando a janela abrir.
		if s.mensagemAutomaticaRecente(ctx, contaID, insc.ConversationID.Bytes) {
			pulados++
			continue
		}
		// As variáveis do template ({{nome}}, {{telefone}}) viram o dado real
		// AQUI, no envio — o template gravado continua com as variáveis, e é o
		// que o operador edita.
		//
		// O passo vai para a fila do número, não sai na hora: é o despachante
		// (envio_automatico.go) que o envia no ritmo do número. A chave amarra
		// inscrição e passo — a rotina que roda de novo não duplica.
		texto := interpolarVariaveis(passos[idx].MessageTemplate, insc.LeadLabel, conv.Phone)
		if _, err := s.enfileirarEnvio(ctx, contaID, EnvioAutomatico{
			Conversa: conv, Origem: "cadencia", Referencia: insc.CadenceID.String(),
			Chave: fmt.Sprintf("cadencia:%s:%d", insc.ID, idx), Texto: texto,
		}, time.Now()); err != nil {
			// Sem autorização (ou pediu para parar): não é falha que passa —
			// a inscrição encerra, com o motivo que a tela da cadência mostra.
			if errors.Is(err, ErrSemAutorizacao) || errors.Is(err, ErrPediuParaParar) || errors.Is(err, conversation.ErrForaDaJanela) ||
				errors.Is(err, errAutomacaoNoFio) || errors.Is(err, errNadaAResponder) {
				motivo := "not_authorized"
				switch {
				case errors.Is(err, ErrPediuParaParar):
					motivo = "opt_out"
				case errors.Is(err, conversation.ErrForaDaJanela):
					// No Instagram, a cadência só fala dentro das 24 horas da
					// última fala do lead; depois, só ele reabre a conversa.
					motivo = "window_closed"
				case errors.Is(err, errAutomacaoNoFio), errors.Is(err, errNadaAResponder):
					// Numa integração, a cadência só fala no fio que aceita
					// (o pós-venda), e só depois que o cliente escreveu nele.
					motivo = "channel_not_allowed"
				}
				_, _ = s.q().PararEnrollmentV1(ctx, dbv1.PararEnrollmentV1Params{ID: insc.ID, AccountID: contaID, StopReason: motivo})
				encerrados++
				continue
			}
			// Sem fila, o passo não avança: tenta de novo no próximo tick.
			s.log.WarnContext(ctx, "passo de cadência não entrou na fila", "inscricao", insc.ID, "err", err)
			pulados++
			continue
		}
		enviados++
		// Entra no razão anti-duplicata: é este registro que faz o cooldown
		// valer também na direção cadência → regra. rule_id nulo = cadência.
		if err := s.q().RegistrarDisparoV1(ctx, dbv1.RegistrarDisparoV1Params{
			AccountID: contaID, ConversationID: insc.ConversationID.Bytes,
			Kind: "cadencia", MessageSent: true,
		}); err != nil {
			s.log.WarnContext(ctx, "passo de cadência sem registro no razão anti-duplicata (a migration 006 não rodou neste banco: deploy/economico/migrar.sh aplicar)", "inscricao", insc.ID, "err", err)
		}

		// Avança: se era o último passo, conclui; senão agenda o próximo.
		if idx+1 >= len(passos) {
			_ = s.q().ConcluirEnrollmentV1(ctx, dbv1.ConcluirEnrollmentV1Params{ID: insc.ID, AccountID: contaID})
			encerrados++
			continue
		}
		proximo := time.Now().Add(time.Duration(passos[idx+1].WaitMinutes) * time.Minute)
		_ = s.q().AvancarEnrollmentV1(ctx, dbv1.AvancarEnrollmentV1Params{
			ID: insc.ID, AccountID: contaID, NextStep: i32(idx + 1), NextRunAt: pgTimestamptz(proximo),
		})
	}

	return gen.FollowupTickResponse{Sent: enviados, Skipped: pulados, Stopped: encerrados}, nil
}

// pararInscricao encerra a inscrição ainda ativa e diz se foi este tick que a
// encerrou: só quem encerra conta a resposta na cadência.
func (s *Servidor) pararInscricao(ctx context.Context, contaID, inscricao uuid.UUID, motivo string) bool {
	n, err := s.q().PararInscricaoAtivaV1(ctx, dbv1.PararInscricaoAtivaV1Params{ID: inscricao, AccountID: contaID, StopReason: motivo})
	if err != nil {
		s.log.WarnContext(ctx, "inscrição de cadência não encerrou", "inscricao", inscricao, "motivo", motivo, "err", err)
		return false
	}
	return n > 0
}

// etapaDaInscricao é o par funil › etapa: o nome da etapa sozinho se repete
// entre funis ("Novo" em todos), e trocar de funil também é mudar de etapa.
func etapaDaInscricao(conv dbv1.Conversation) string {
	return conv.Funnel + " › " + conv.Stage
}

// RodarTickDeTodasAsContas roda o tick de cada conta. É o que o worker chama no
// cron de minuto a minuto (cadencia:tick, payload vazio).
//
// Cross-tenant de propósito (job de plataforma). Devolve quantos passos saíram e
// quantas contas foram varridas.
func (s *Servidor) RodarTickDeTodasAsContas(ctx context.Context) (enviados, contas int, err error) {
	todas, err := s.q().ListarTodasAsContasV1(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range todas {
		r, e := s.RodarTickCadencia(ctx, c.ID)
		if e != nil {
			s.log.WarnContext(ctx, "tick de cadência da conta falhou", "conta", c.ID, "err", e)
			continue
		}
		enviados += r.Sent
		contas++
	}
	return enviados, contas, nil
}

// avaliadorDeExpediente devolve uma função que diz se um instante está dentro do
// horário comercial do agente da conta. Sem agente, considera sempre aberto —
// melhor enviar do que travar o reengajamento.
//
// A checagem em si é a mesma do turno normal (dentroDoHorario, em
// ingestao_whatsapp.go) — reusar em vez de reimplementar é o que evita duas
// leituras divergentes do mesmo expediente. A versão anterior tinha a própria
// conversão (minutosDoDia) e tratava business_end "00:00" como meia-noite
// LITERAL (minuto 0) em vez de fim de dia: para uma conta com expediente
// 07:00–00:00 a janela virava "minuto ≥ 420 E minuto < 0", impossível — a
// cadência nunca considerava estar dentro do horário, e nenhum passo saía,
// silenciosamente, para sempre. dentroDoHorario já trata isso certo (janela
// cruzando a meia-noite vira OU, não E).
func (s *Servidor) avaliadorDeExpediente(ctx context.Context, contaID uuid.UUID) func(time.Time) bool {
	a, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return func(time.Time) bool { return true }
	}
	return func(t time.Time) bool {
		return dentroDoHorario(a.BusinessStart, a.BusinessEnd, a.Timezone, t)
	}
}
