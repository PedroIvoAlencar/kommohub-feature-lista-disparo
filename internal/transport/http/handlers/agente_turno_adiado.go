package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// O turno que ficou para a abertura.
//
// Fora do expediente, a ingestão descartava o turno e pronto: quem escrevia
// 19h05 nunca recebia resposta, nem às 8h do dia seguinte. Três lugares
// prometiam o contrário — agent.ErrForaDoHorario ("não descarta o turno,
// agenda para a abertura"), o COMMENT da migração 00006 e o contrato — e a
// promessa nunca teve implementação.
//
// Esta passada é a implementação, e ela não constrói agendador nenhum: o tick
// já roda a cada cinco minutos, e a idempotência vem de graça do cadeado que a
// ingestão já usa, com chave (conversa, mensagem de entrada).

// janelaDoTurnoAdiado é até onde vale a pena voltar. Responder às 8h uma
// mensagem de anteontem é pior do que não responder: o lead já resolveu a
// vida, e a resposta chega como descaso, não como atendimento.
const janelaDoTurnoAdiado = 14 * time.Hour

// tetoDeTurnosAdiadosPorPassada segura a rajada da abertura. Vinte respostas
// saindo no mesmo minuto num canal não oficial é como se perde um número — o
// resto espera os próximos cinco minutos, que é o intervalo do tick.
const tetoDeTurnosAdiadosPorPassada = 20

// RodarTurnosAdiadosDaConta responde quem escreveu fora do expediente, quando
// o expediente abre. Devolve quantos turnos rodaram.
func (s *Servidor) RodarTurnosAdiadosDaConta(ctx context.Context, contaID uuid.UUID, janela time.Duration) (int, error) {
	// Conta sem agente não tem turno a adiar — e não é erro de plataforma:
	// o laço de todas as contas passaria por aqui a cada cinco minutos
	// reportando falha de uma conta que simplesmente não usa IA.
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	if err != nil {
		return 0, nil //nolint:nilerr // ausência de agente é estado, não falha
	}
	// O interruptor é da conta: sem ele, o deploy não muda o comportamento de
	// ninguém.
	if !agente.Active || !agente.ResponderForaDoHorario {
		return 0, nil
	}
	// A passada só faz sentido DENTRO do expediente — ela existe justamente
	// para não falar de madrugada.
	if !dentroDoHorario(agente.BusinessStart, agente.BusinessEnd, agente.Timezone, time.Now()) {
		return 0, nil
	}

	convs, err := s.q().ListarConversasAguardandoRespostaV1(ctx, dbv1.ListarConversasAguardandoRespostaV1Params{
		AccountID: contaID,
		Desde:     pgTimestamptz(time.Now().Add(-janela)),
		Lim:       tetoDeTurnosAdiadosPorPassada,
	})
	if err != nil {
		return 0, err
	}

	rodados := 0
	for _, conv := range convs {
		if !s.iaAtendeNesteNumero(ctx, contaID, conv.ID) {
			continue
		}
		ult, err := s.q().UltimaMensagemDaConversaV1(ctx, dbv1.UltimaMensagemDaConversaV1Params{
			ConversationID: conv.ID, AccountID: contaID,
		})
		if err != nil || ult.Direction != "in" {
			continue
		}
		// O MESMO cadeado da ingestão: a chave é (conversa, mensagem de
		// entrada), então a passada seguinte — daqui a cinco minutos — não
		// responde de novo à mesma mensagem. Sem isto o lead receberia a
		// mesma resposta a cada tick.
		if n, err := s.q().ReivindicarTurnoV1(ctx, dbv1.ReivindicarTurnoV1Params{
			ConversationID: conv.ID, InboundMessageID: ult.ID,
		}); err != nil {
			s.log.WarnContext(ctx, "sem o cadeado do turno adiado; pulando para não responder em duplicata",
				"conversa", conv.ID, "err", err)
			continue // aqui a falha é FECHADA: responder duas vezes é pior que esperar
		} else if n == 0 {
			continue
		}

		if _, err := s.RodarTurnoAgente(ctx, contaID, conv.ID); err != nil {
			if !errors.Is(err, agent.ErrAgenteDesligado) && !errors.Is(err, agent.ErrSemChave) {
				s.log.WarnContext(ctx, "turno adiado falhou", "conversa", conv.ID, "err", err)
			}
			continue
		}
		rodados++
	}
	if rodados > 0 {
		s.log.InfoContext(ctx, "turnos adiados respondidos na abertura",
			"conta", contaID, "turnos", rodados)
	}
	return rodados, nil
}

// RodarTurnosAdiadosDeTodasAsContas é o laço de plataforma do tick.
// Cross-tenant de propósito; erro de uma conta não derruba as demais.
func (s *Servidor) RodarTurnosAdiadosDeTodasAsContas(ctx context.Context) (turnos, contas int, err error) {
	todas, err := s.q().ListarTodasAsContasV1(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range todas {
		n, err := s.RodarTurnosAdiadosDaConta(ctx, c.ID, janelaDoTurnoAdiado)
		if err != nil {
			s.log.WarnContext(ctx, "turnos adiados da conta falharam", "conta", c.ID, "err", err)
			continue
		}
		turnos += n
		contas++
	}
	return turnos, contas, nil
}
