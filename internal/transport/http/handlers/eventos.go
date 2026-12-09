package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
	"github.com/agenciabs7/kommohub/internal/transport/sse"
)

// IssueStreamTicket grava o cookie httpOnly kh_stream com o MESMO access token
// da requisição. EventSource não envia cabeçalhos, então o stream autentica por
// esse cookie — emitido aqui, com o bearer normal, antes de o painel conectar.
// A validade acompanha a do token: expirou, o stream toma 401 na reconexão e o
// painel pede outro bilhete depois de renovar a sessão.
func (s *Servidor) IssueStreamTicket(ctx context.Context, req gen.IssueStreamTicketRequestObject) (gen.IssueStreamTicketResponseObject, error) {
	claims, err := s.autorizarConta(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	token, ok := transport.TokenDo(ctx)
	if !ok {
		return nil, transport.Unauthorized("Faça login para continuar.")
	}

	maxAge := 1
	if claims.ExpiresAt != nil {
		if resta := int(time.Until(claims.ExpiresAt.Time).Seconds()); resta > 1 {
			maxAge = resta
		}
	}
	c := &http.Cookie{ //nolint:gosec // Secure condicional por ambiente, como o refresh
		Name:     transport.NomeCookieStream,
		Value:    token,
		Path:     "/api/accounts",
		HttpOnly: true,
		Secure:   s.cookieSeguro,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	}
	cookie := c.String()
	return gen.IssueStreamTicket204Response{
		Headers: gen.IssueStreamTicket204ResponseHeaders{SetCookie: &cookie},
	}, nil
}

// publicarEvento avisa as abas abertas do painel que algo desta conversa
// mudou. Nil-safe de propósito: o tick e a varredura não têm hub, e uma
// publicação perdida não pode custar o fluxo principal — o evento não carrega
// estado, só manda o painel revalidar o cache.
func (s *Servidor) publicarEvento(ctx context.Context, contaID uuid.UUID, tipo string, conversaID uuid.UUID) {
	if s.eventos == nil {
		return
	}
	dados := map[string]any{"type": tipo, "conversation_id": conversaID, "at": time.Now().UTC()}
	if err := s.eventos.Publicar(ctx, contaID.String(), tipo, dados); err != nil {
		s.log.WarnContext(ctx, "não publiquei o evento de tempo real",
			"conta", contaID, "tipo", tipo, "err", err)
	}
}

// Reexporta os nomes dos eventos para os pontos de escrita não importarem sse.
const (
	eventoMensagemCriada   = sse.EventoMensagemCriada
	eventoConversaAlterada = sse.EventoConversaAlterada
)
