package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// Fala automática do canal. O Kommo do cliente pode ter um canal de WhatsApp
// no MESMO número, e os Salesbots dele ("Olá, meu nome é Cindy…", "estamos
// fora do nosso horário…", a sequência de imóveis) chegam aqui como fromMe —
// igual a um atendente escrevendo no celular. Tratados como gente, eles
// assumiam a conversa e a IA calava: em 15/10/2026, 21 de 25 leads que a IA
// atendeu numa conta viraram "Equipe" por causa deles, e no dia seguinte só 3
// de 91 conversas seguiam com ela.
//
// O evento não traz nada que separe robô de pessoa — os dois saem pelo mesmo
// aparelho do canal. Quem separa é o comportamento: robô repete o mesmo texto
// em conversa atrás de conversa. Só que atendente também repete: na Sonhar,
// "Dados para entrega… CPF" e a chave PIX saem do celular de quem atende em
// conversa atrás de conversa, e como regra geral isso deixava a IA falando
// junto com a equipe. Por isso a exceção é opção do agente
// (ignorar_fala_automatica), desligada por padrão: sem ela, toda fala da
// equipe pausa a IA; com ela, a conta aceita que resposta pronta passe por
// robô em troca de o Salesbot não calar a IA.

const (
	// Em quantas OUTRAS conversas a mesma fala precisa ter saído para contar
	// como robô. Com 2, a terceira vez já é reconhecida; o Salesbot de uma conta
	// ativa dispara dezenas de vezes por semana.
	outrasConversasDaFalaAutomatica = 2
	// Até onde olhar para trás. Uma semana alcança o robô que dispara pouco (a
	// ausência de fim de semana) sem pesar na consulta.
	janelaDaFalaAutomatica = 7 * 24 * time.Hour
	// Quantas mensagens o turno recua procurando a do lead. O Salesbot manda
	// de uma a quatro bolhas seguidas.
	recuoAteAFalaDoLead = 6
)

// falaAutomaticaDoCanal diz se uma fala nossa que entrou por fora da
// plataforma é de robô. Na dúvida — sem texto (áudio), erro de banco — diz que
// não: o erro para esse lado é o comportamento de antes, a pessoa assume.
func (s *Servidor) falaAutomaticaDoCanal(ctx context.Context, contaID, convID uuid.UUID, texto string) bool {
	if strings.TrimSpace(texto) == "" || !s.contaIgnoraFalaAutomatica(ctx, contaID) {
		return false
	}
	n, err := s.q().ContarConversasComAMesmaFalaNossaV1(ctx, dbv1.ContarConversasComAMesmaFalaNossaV1Params{
		AccountID:      contaID,
		ConversationID: convID,
		Desde:          time.Now().Add(-janelaDaFalaAutomatica),
		Texto:          texto,
	})
	if err != nil {
		s.log.WarnContext(ctx, "não consegui conferir se a fala é automática; tratando como de uma pessoa",
			"conversa", convID, "err", err)
		return false
	}
	return n >= outrasConversasDaFalaAutomatica
}

// contaIgnoraFalaAutomatica diz se a conta ligou a exceção do robô do canal.
// Erro de leitura vale como desligada: a fala pausa a IA, que é a regra.
func (s *Servidor) contaIgnoraFalaAutomatica(ctx context.Context, contaID uuid.UUID) bool {
	agente, err := s.q().BuscarAgenteV1(ctx, contaID)
	return err == nil && agente.IgnorarFalaAutomatica
}

// falaDoLeadAResponder acha a mensagem que o turno responde: a última do lead,
// desde que depois dela só tenham saído falas automáticas do canal. O
// Salesbot dispara 2 a 5 segundos depois do lead, dentro do debounce — sem
// este recuo a última mensagem era sempre a dele, e a IA nunca falava com
// lead novo.
func (s *Servidor) falaDoLeadAResponder(ctx context.Context, contaID, convID uuid.UUID) (dbv1.Message, bool) {
	msgs, err := s.q().UltimasMensagensDaConversaV1(ctx, dbv1.UltimasMensagensDaConversaV1Params{
		ConversationID: convID, AccountID: contaID, Limite: recuoAteAFalaDoLead,
	})
	if err != nil {
		return dbv1.Message{}, false
	}
	for _, m := range msgs {
		if m.Direction == "in" {
			return m, true
		}
		if m.Author == "human" && s.falaAutomaticaDoCanal(ctx, contaID, convID, m.Body) {
			continue
		}
		return dbv1.Message{}, false // a IA ou uma pessoa já respondeu
	}
	return dbv1.Message{}, false
}
