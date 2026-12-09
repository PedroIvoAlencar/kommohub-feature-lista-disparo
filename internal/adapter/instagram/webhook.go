package instagram

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// O envelope que a Meta entrega: até mil atualizações por POST, agrupadas por
// conta do Instagram (entry). Mensagens vêm em "messaging"; comentários, em
// "changes".
type envelope struct {
	Objeto string    `json:"object"`
	Contas []entrada `json:"entry"`
}

type entrada struct {
	ID        idMeta       `json:"id"`
	Mensagens []mensageria `json:"messaging"`
	Mudancas  []mudanca    `json:"changes"`
}

type mensageria struct {
	De       pessoa `json:"sender"`
	Para     pessoa `json:"recipient"`
	Em       int64  `json:"timestamp"`
	Mensagem *struct {
		MID          string          `json:"mid"`
		Texto        string          `json:"text"`
		Eco          bool            `json:"is_echo"`
		Apagada      bool            `json:"is_deleted"`
		NaoSuportada bool            `json:"is_unsupported"`
		Anexos       []anexoRecebido `json:"attachments"`
		RespostaA    *struct {
			Story *struct {
				URL string `json:"url"`
			} `json:"story"`
		} `json:"reply_to"`
		Referencia *referencia `json:"referral"`
	} `json:"message"`
	Postback *struct {
		MID    string `json:"mid"`
		Titulo string `json:"title"`
	} `json:"postback"`
	Referencia *referencia `json:"referral"`
}

type pessoa struct {
	ID idMeta `json:"id"`
}

type anexoRecebido struct {
	Tipo  string `json:"type"`
	Carga struct {
		URL string `json:"url"`
	} `json:"payload"`
}

type referencia struct {
	Ref       string `json:"ref"`
	AnuncioID idMeta `json:"ad_id"`
	Contexto  *struct {
		Titulo string `json:"ad_title"`
	} `json:"ads_context_data"`
}

type mudanca struct {
	Campo string `json:"field"`
	Valor struct {
		ID    idMeta `json:"id"`
		Texto string `json:"text"`
		PaiID idMeta `json:"parent_id"`
		De    struct {
			ID      idMeta `json:"id"`
			Usuario string `json:"username"`
		} `json:"from"`
		Midia struct {
			ID idMeta `json:"id"`
		} `json:"media"`
	} `json:"value"`
}

// InterpretarWebhook normaliza o corpo que a Meta entregou. O que o KommoHub
// não usa (reações, "visto", mensagem apagada) fica de fora aqui mesmo, para o
// resto do código não precisar saber que existe.
func (c *Cliente) InterpretarWebhook(corpo []byte) ([]conversation.EventoInstagram, error) {
	var env envelope
	if err := json.Unmarshal(corpo, &env); err != nil {
		return nil, fmt.Errorf("instagram: webhook ilegível: %w", err)
	}
	if env.Objeto != "" && env.Objeto != "instagram" {
		return nil, nil
	}
	var eventos []conversation.EventoInstagram
	for _, e := range env.Contas {
		conta := string(e.ID)
		for _, m := range e.Mensagens {
			if ev, ok := daMensageria(conta, m); ok {
				eventos = append(eventos, ev)
			}
		}
		for _, ch := range e.Mudancas {
			if ch.Campo != "comments" || ch.Valor.ID == "" {
				continue
			}
			eventos = append(eventos, conversation.EventoInstagram{
				Tipo: conversation.EventoComentarioInstagram, ContaIG: conta,
				De: string(ch.Valor.De.ID), Usuario: ch.Valor.De.Usuario,
				IDExterno: conversation.IDExterno(ch.Valor.ID), Texto: ch.Valor.Texto,
				MidiaID: string(ch.Valor.Midia.ID), ComentPaiID: string(ch.Valor.PaiID),
				Em: time.Now(),
			})
		}
	}
	return eventos, nil
}

func daMensageria(conta string, m mensageria) (conversation.EventoInstagram, bool) {
	ev := conversation.EventoInstagram{
		Tipo: conversation.EventoMensagemInstagram, ContaIG: conta,
		De: string(m.De.ID), Para: string(m.Para.ID), Em: emMilissegundos(m.Em),
	}
	switch {
	case m.Mensagem != nil:
		msg := m.Mensagem
		if msg.MID == "" || msg.Apagada || msg.NaoSuportada && msg.Texto == "" && len(msg.Anexos) == 0 {
			return ev, false
		}
		ev.IDExterno = conversation.IDExterno(msg.MID)
		ev.Texto = msg.Texto
		ev.Eco = msg.Eco
		for _, a := range msg.Anexos {
			if a.Tipo == "story_mention" {
				ev.MencaoEmStory = true
			}
			ev.Anexos = append(ev.Anexos, conversation.AnexoInstagram{Tipo: a.Tipo, URL: a.Carga.URL})
		}
		if msg.RespostaA != nil && msg.RespostaA.Story != nil {
			ev.RespostaAStory = true
			ev.StoryURL = msg.RespostaA.Story.URL
		}
		ev.Anuncio = daReferencia(msg.Referencia)
		return ev, true
	case m.Postback != nil && m.Postback.MID != "":
		// Botão tocado (ice breaker, menu): para a conversa, é o que o lead
		// disse.
		ev.IDExterno = conversation.IDExterno(m.Postback.MID)
		ev.Texto = m.Postback.Titulo
		return ev, true
	case m.Referencia != nil:
		ev.Tipo = conversation.EventoReferenciaInstagram
		ev.Anuncio = daReferencia(m.Referencia)
		return ev, ev.Anuncio != nil
	}
	return ev, false
}

func daReferencia(r *referencia) *conversation.AnuncioInstagram {
	if r == nil || (r.AnuncioID == "" && strings.TrimSpace(r.Ref) == "") {
		return nil
	}
	a := &conversation.AnuncioInstagram{ID: string(r.AnuncioID), Ref: r.Ref}
	if r.Contexto != nil {
		a.Titulo = r.Contexto.Titulo
	}
	return a
}

func emMilissegundos(ms int64) time.Time {
	if ms <= 0 {
		return time.Now()
	}
	return time.UnixMilli(ms)
}
