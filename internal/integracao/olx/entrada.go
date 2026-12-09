package olx

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/integracao/olx/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A entrada dos webhooks. A OLX dá 5 segundos ao lead e não reenvia: a rota
// confere quem mandou, guarda o corpo como chegou com um insert e responde.
// Ler, decidir e avisar o núcleo é trabalho de outro laço — com o serviço
// lento ou o núcleo fora do ar, o lead espera aqui em vez de se perder.

// tetoDaEntrada: uma mensagem de chat ou um lead cabem com folga.
const tetoDaEntrada = 256 << 10

// tipoDaEntrada é o tipo guardado na caixa para cada webhook.
var tipoDaEntrada = map[string]string{webhookChat: "chat", webhookLead: "lead", webhookAnuncio: "anuncio"}

func (s *Servico) receber(webhook string) http.HandlerFunc {
	tipo := tipoDaEntrada[webhook]
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !s.ipPermitido(r) {
			s.log.WarnContext(ctx, "webhook da OLX de um IP fora da lista; recusado", "webhook", webhook, "ip", ipDoCliente(r))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		c, err := s.q().ConexaoPeloSegredo(ctx, hashDoSegredo(r.PathValue("segredo")))
		if errors.Is(err, pgx.ErrNoRows) || err == nil && c.Status == protocolo.ConexaoDesconectada {
			// Segredo que não existe, ou de quem desconectou: o 404 mostra o
			// erro a quem olhar na OLX, e nada é guardado.
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err != nil {
			s.log.ErrorContext(ctx, "webhook da OLX sem conseguir ler a conexão", "webhook", webhook, "err", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if webhook != webhookChat && !s.tokenConfere(c, r) {
			s.log.WarnContext(ctx, "webhook da OLX com o token errado; recusado", "webhook", webhook, "conta", c.AccountID, "vendedor", c.Externo)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		corpo, err := io.ReadAll(io.LimitReader(r.Body, tetoDaEntrada))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := s.q().AnotarEntrada(ctx, banco.AnotarEntradaParams{
			AccountID: c.AccountID, ConexaoID: c.ID, Tipo: tipo, Chave: chaveDaEntrada(tipo, corpo), Corpo: string(corpo),
		}); err != nil {
			s.log.ErrorContext(ctx, "webhook da OLX não guardado", "webhook", webhook, "conta", c.AccountID, "err", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

// tokenConfere: o lead e o aviso de anúncio trazem no Authorization o token
// combinado no cadastro. A OLX não diz se vem com "Bearer" na frente; os dois
// valem. Sem o cabeçalho, vale o segredo da URL — a página da OLX é ambígua,
// e recusar um lead que ela não reenvia seria perdê-lo; o token errado, esse
// é recusado.
func (s *Servico) tokenConfere(c banco.Conexao, r *http.Request) bool {
	enviado := strings.TrimSpace(r.Header.Get("Authorization"))
	if enviado == "" {
		s.log.InfoContext(r.Context(), "webhook da OLX sem o token no Authorization; vale o segredo da URL",
			"conta", c.AccountID, "vendedor", c.Externo)
		return true
	}
	enviado = strings.TrimSpace(strings.TrimPrefix(enviado, "Bearer "))
	_, chave, err := s.segredosDaConexao(c)
	if err != nil {
		s.log.ErrorContext(r.Context(), "token dos webhooks ilegível", "conexao", c.ID, "err", err)
		return false
	}
	return subtle.ConstantTimeCompare([]byte(enviado), []byte(chave)) == 1
}

// chaveDaEntrada deduplica: a mesma mensagem (ou o mesmo lead) entregue duas
// vezes entra uma só. Sem o id da OLX, vale o hash do corpo.
func chaveDaEntrada(tipo string, corpo []byte) string {
	campo := map[string]string{"chat": "messageId", "lead": "externalId"}[tipo]
	if campo != "" {
		var m map[string]any
		if json.Unmarshal(corpo, &m) == nil {
			if v, ok := m[campo].(string); ok && strings.TrimSpace(v) != "" {
				return campo + ":" + strings.TrimSpace(v)
			}
		}
	}
	h := sha256.Sum256(corpo)
	return "corpo:" + hex.EncodeToString(h[:])
}

// ipPermitido confere a origem quando a instalação definiu a lista.
func (s *Servico) ipPermitido(r *http.Request) bool {
	if len(s.cfg.ips) == 0 {
		return true
	}
	ip, err := netip.ParseAddr(ipDoCliente(r))
	return err == nil && slices.Contains(s.cfg.ips, ip.Unmap())
}

// ipDoCliente é quem chamou. Atrás do proxy (o Traefik do Coolify), é o
// último endereço do X-Forwarded-For — o que o proxy acrescentou; os
// anteriores vêm de quem chamou e podem ser inventados.
func ipDoCliente(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		partes := strings.Split(xff, ",")
		return strings.TrimSpace(partes[len(partes)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
