package uazapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// O uazapi guarda as mensagens da instância por até 7 dias e responde por
// chat em POST /message/find, da mais nova para a mais antiga. Quando o número
// é pareado de novo, o WhatsApp sincroniza o histórico recente para lá — é
// isso que deixa ver o que a equipe disse enquanto o webhook não chegava.
var _ conversation.HistoricoDoAparelho = (*Provider)(nil)

// FalasDoChat lê as últimas mensagens do chat com o contato.
func (p *Provider) FalasDoChat(ctx context.Context, conta conversation.Credenciais, para string, limite int) ([]conversation.FalaDoAparelho, error) {
	corpo, err := p.chamar(ctx, conta, http.MethodPost, "/message/find", map[string]any{
		"chatid": chatDoContato(para),
		"limit":  limite,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Messages []struct {
			FromMe           bool   `json:"fromMe"`
			WasSentByAPI     bool   `json:"wasSentByApi"`
			Text             string `json:"text"`
			MessageTimestamp int64  `json:"messageTimestamp"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(corpo, &resp); err != nil {
		return nil, fmt.Errorf("resposta da busca de mensagens em formato inesperado: %w", err)
	}
	falas := make([]conversation.FalaDoAparelho, 0, len(resp.Messages))
	for _, m := range resp.Messages {
		falas = append(falas, conversation.FalaDoAparelho{
			DeNos:   m.FromMe,
			PelaAPI: m.WasSentByAPI,
			Texto:   m.Text,
			Em:      instanteDaMensagem(m.MessageTimestamp),
		})
	}
	return falas, nil
}

// chatDoContato monta o chatid que o uazapi espera. O telefone que guardamos
// já é o do JID (sem o nono dígito quando o WhatsApp não o usa), então basta o
// sufixo; um identificador que já vem com domínio (@lid, @s.whatsapp.net) vai
// como está.
func chatDoContato(para string) string {
	if strings.Contains(para, "@") {
		return para
	}
	return para + "@s.whatsapp.net"
}

// instanteDaMensagem lê o messageTimestamp, que o uazapi documenta em
// milissegundos. Um valor em segundos (o formato do webhook de alguns
// servidores antigos) é reconhecido pelo tamanho e convertido.
func instanteDaMensagem(ts int64) time.Time {
	switch {
	case ts <= 0:
		return time.Time{}
	case ts < 1e12:
		return time.Unix(ts, 0)
	default:
		return time.UnixMilli(ts)
	}
}
