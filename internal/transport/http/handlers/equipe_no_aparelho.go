package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// Atendimento que a IA não viu. A conversa só existe para nós a partir da
// primeira mensagem que o webhook entrega, e a regra do handoff — fala da
// equipe pausa a IA — só vale para a fala que passou por aqui. Em 16/10/2026 o
// WhatsApp da Sonhar voltou a entregar às 17h07, depois de dias fora: o João
// estava no meio de uma compra com a atendente pelo celular, escreveu às
// 17h12, e para nós aquilo era uma conversa nova, sem ninguém da equipe — a IA
// respondeu duas vezes por cima da venda até a atendente escrever de novo.
//
// O aparelho sabe o que nós não sabemos: ele guarda o chat. Quando a fala do
// lead chega numa conversa que pode ter perdido mensagens — nova para nós, ou
// depois de um silêncio nosso —, perguntamos ao aparelho se alguém da equipe
// falou com ele nesse meio-tempo. Se falou, a conversa nasce com a equipe,
// exatamente como teria ficado se o webhook tivesse entregue aquela fala.

const (
	// Silêncio nosso a partir do qual pode ter havido fala da equipe que não
	// vimos. Com o webhook entregando, a fala da equipe já passou por aqui e
	// já pausou a conversa — perguntar ao aparelho a cada mensagem seria custo
	// sem informação.
	lacunaQuePedeOAparelho = 30 * time.Minute
	// Quantas mensagens do chat ler. Um atendimento em andamento tem fala da
	// equipe entre as últimas; trinta folgam para a rajada de mensagens do lead.
	falasLidasNoAparelho = 30
	// A leitura roda dentro do webhook: um provedor lento não pode segurar a
	// entrega das outras mensagens. Sem resposta a tempo, a regra de antes vale.
	esperaPeloAparelho = 3 * time.Second
	// O uazapi guarda o chat por até 7 dias; antes disso não há o que ler.
	memoriaDoAparelho = 7 * 24 * time.Hour
)

// equipeJaAtendiaNoAparelho diz se, antes desta fala do lead, alguém da equipe
// falou com ele por fora da plataforma sem que a fala tenha chegado a nós.
// Devolve a fala encontrada, para o log. Na dúvida — provedor que não lê
// histórico, sem credencial, erro, demora — diz que não: o erro para esse lado
// é o comportamento de antes, a IA atende.
func (s *Servidor) equipeJaAtendiaNoAparelho(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, ev conversation.EventoEntrada) (conversation.FalaDoAparelho, bool) {
	if conv.Human || conv.Paused {
		return conversation.FalaDoAparelho{}, false // a IA já não atende
	}
	historico, ok := s.whatsapp.(conversation.HistoricoDoAparelho)
	if !ok || s.credenciais == nil {
		// Sem provedor que leia histórico, ou sem cofre para abrir o token do
		// número, não há aparelho a perguntar.
		return conversation.FalaDoAparelho{}, false
	}

	ouvidoPorUltimo, ok := s.falaAnteriorQueOuvimos(ctx, contaID, conv.ID, ev)
	if !ok {
		return conversation.FalaDoAparelho{}, false
	}
	if !ouvidoPorUltimo.IsZero() && ev.Em.Sub(ouvidoPorUltimo) < lacunaQuePedeOAparelho {
		return conversation.FalaDoAparelho{}, false
	}

	creds, err := s.credenciaisDaConversa(ctx, contaID, conv.ID)
	if err != nil {
		return conversation.FalaDoAparelho{}, false
	}
	ctxAparelho, cancelar := context.WithTimeout(ctx, esperaPeloAparelho)
	defer cancelar()
	falas, err := historico.FalasDoChat(ctxAparelho, creds, chatDoLead(ev, conv), falasLidasNoAparelho)
	if err != nil {
		s.log.WarnContext(ctx, "não consegui ler o chat no aparelho; a IA atende como antes",
			"conta", contaID, "conversa", conv.ID, "err", err)
		return conversation.FalaDoAparelho{}, false
	}

	// Só conta o que veio depois da última fala que ouvimos: o que é anterior
	// a ela já passou pela regra do handoff quando chegou.
	piso := ev.Em.Add(-memoriaDoAparelho)
	if ouvidoPorUltimo.After(piso) {
		piso = ouvidoPorUltimo
	}
	for _, f := range falas {
		if !f.DeNos || f.PelaAPI {
			continue // fala do lead, ou nossa pela integração (a IA, o painel)
		}
		if !f.Em.After(piso) || f.Em.After(ev.Em) {
			continue
		}
		if s.falaAutomaticaDoCanal(ctx, contaID, conv.ID, f.Texto) {
			continue // robô do canal, na conta que pediu para ignorá-lo
		}
		return f, true
	}
	return conversation.FalaDoAparelho{}, false
}

// falaAnteriorQueOuvimos é quando a conversa teve a última mensagem antes
// desta. Zero quando esta é a primeira. O segundo retorno é falso só em erro
// de leitura.
func (s *Servidor) falaAnteriorQueOuvimos(ctx context.Context, contaID, convID uuid.UUID, ev conversation.EventoEntrada) (time.Time, bool) {
	msgs, err := s.q().UltimasMensagensDaConversaV1(ctx, dbv1.UltimasMensagensDaConversaV1Params{
		ConversationID: convID, AccountID: contaID, Limite: 2,
	})
	if err != nil {
		return time.Time{}, false
	}
	esta := string(ev.IDExterno)
	for _, m := range msgs {
		if m.ExternalID != nil && *m.ExternalID == esta {
			continue
		}
		return m.CreatedAt.Time, true
	}
	return time.Time{}, true
}

// chatDoLead é o identificador do chat no aparelho: o telefone do JID, ou o
// próprio @lid quando o contato só se expõe por ele.
func chatDoLead(ev conversation.EventoEntrada, conv dbv1.Conversation) string {
	if strings.HasSuffix(ev.Telefone, "@lid") {
		return ev.Telefone
	}
	if fone := telefoneDoJID(ev.Telefone); fone != "" {
		return fone
	}
	return conv.Phone
}
