package instagram

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// A marca da resposta humana fora das primeiras 24 horas. É o formato da
// Messenger Platform, que o Direct segue.
const (
	tipoComMarca = "MESSAGE_TAG"
	marcaHumana  = "HUMAN_AGENT"
)

type destinatario struct {
	ID         string `json:"id,omitempty"`
	Comentario string `json:"comment_id,omitempty"`
}

type pedidoDeEnvio struct {
	Para  destinatario `json:"recipient"`
	Tipo  string       `json:"messaging_type,omitempty"`
	Marca string       `json:"tag,omitempty"`
	Msg   *mensagem    `json:"message,omitempty"`
	Acao  string       `json:"sender_action,omitempty"`
}

type mensagem struct {
	Texto string `json:"text,omitempty"`
	Anexo *anexo `json:"attachment,omitempty"`
}

type anexo struct {
	Tipo  string            `json:"type"`
	Carga map[string]string `json:"payload"`
}

type respostaDeEnvio struct {
	MensagemID string `json:"message_id"`
}

func (c *Cliente) enviar(ctx context.Context, d conversation.DestinoInstagram, p pedidoDeEnvio) (conversation.IDExterno, error) {
	return c.enviarCom(ctx, c.http, d, p)
}

func (c *Cliente) enviarCom(ctx context.Context, cli *http.Client, d conversation.DestinoInstagram, p pedidoDeEnvio) (conversation.IDExterno, error) {
	var r respostaDeEnvio
	if err := c.chamarCom(ctx, cli, http.MethodPost, c.urlGraph("/"+url.PathEscape(d.ContaIG)+"/messages", nil), d.Token, p, &r); err != nil {
		return "", err
	}
	if r.MensagemID == "" {
		return "", errSemID
	}
	return conversation.IDExterno(r.MensagemID), nil
}

func comMarca(p pedidoDeEnvio, tagHumana bool) pedidoDeEnvio {
	if tagHumana {
		p.Tipo, p.Marca = tipoComMarca, marcaHumana
	}
	return p
}

// EnviarTexto manda uma mensagem de texto.
func (c *Cliente) EnviarTexto(ctx context.Context, d conversation.DestinoInstagram, texto string, tagHumana bool) (conversation.IDExterno, error) {
	if len(texto) > conversation.LimiteDeTextoInstagram {
		return "", fmt.Errorf("instagram: a mensagem tem %d bytes; o Direct aceita até %d", len(texto), conversation.LimiteDeTextoInstagram)
	}
	return c.enviar(ctx, d, comMarca(pedidoDeEnvio{Para: destinatario{ID: d.Para}, Msg: &mensagem{Texto: texto}}, tagHumana))
}

// tiposDeAnexo traduz o tipo de mídia do domínio para o do Direct. Nota de voz
// vai como áudio: o Direct não tem a bolha de nota de voz do WhatsApp.
var tiposDeAnexo = map[conversation.TipoMidia]string{
	conversation.MidiaImagem:    "image",
	conversation.MidiaVideo:     "video",
	conversation.MidiaDocumento: "file",
	conversation.MidiaNotaDeVoz: "audio",
}

// EnviarMidia manda um anexo pelo endereço; a Meta baixa o arquivo de lá.
func (c *Cliente) EnviarMidia(ctx context.Context, d conversation.DestinoInstagram, tipo conversation.TipoMidia, endereco string, tagHumana bool) (conversation.IDExterno, error) {
	t, ok := tiposDeAnexo[tipo]
	if !ok {
		return "", fmt.Errorf("instagram: o Direct não manda mídia do tipo %q", tipo)
	}
	return c.enviarCom(ctx, c.midia, d, comMarca(pedidoDeEnvio{
		Para: destinatario{ID: d.Para},
		Msg:  &mensagem{Anexo: &anexo{Tipo: t, Carga: map[string]string{"url": endereco}}},
	}, tagHumana))
}

// Digitando mostra ao lead que a resposta está sendo escrita. A Meta exige a
// ação num pedido próprio, sem mensagem junto.
func (c *Cliente) Digitando(ctx context.Context, d conversation.DestinoInstagram) error {
	return c.chamar(ctx, http.MethodPost, c.urlGraph("/"+url.PathEscape(d.ContaIG)+"/messages", nil), d.Token,
		pedidoDeEnvio{Para: destinatario{ID: d.Para}, Acao: "typing_on"}, nil)
}

// ResponderComentario manda a resposta privada, no Direct, ao autor do
// comentário.
func (c *Cliente) ResponderComentario(ctx context.Context, token, contaIG, comentarioID, texto string) (conversation.IDExterno, error) {
	if len(texto) > conversation.LimiteDeTextoInstagram {
		return "", fmt.Errorf("instagram: a resposta tem %d bytes; o Direct aceita até %d", len(texto), conversation.LimiteDeTextoInstagram)
	}
	return c.enviar(ctx, conversation.DestinoInstagram{Token: token, ContaIG: contaIG},
		pedidoDeEnvio{Para: destinatario{Comentario: comentarioID}, Msg: &mensagem{Texto: texto}})
}
