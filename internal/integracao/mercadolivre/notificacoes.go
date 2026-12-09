package mercadolivre

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A notificação do Mercado Livre diz só QUE algo mudou (o recurso) — o quê
// mudou se descobre buscando o recurso. E ela exige 200 em até 500 ms, senão o
// tópico pode ser desligado no app. Por isso a rota que recebe faz um insert e
// responde; buscar, normalizar e avisar o núcleo é de processarNotificacoes.

// notificacaoDoML é o corpo que o Mercado Livre manda.
type notificacaoDoML struct {
	Resource      string `json:"resource"`
	UserID        int64  `json:"user_id"`
	Topic         string `json:"topic"`
	ApplicationID int64  `json:"application_id"`
	Attempts      int    `json:"attempts"`
	Sent          string `json:"sent"`
	Received      string `json:"received"`
}

// receberNotificacao responde 200 SEMPRE que conseguiu ler — inclusive para o
// que vai ser descartado. Um 4xx não ensinaria nada ao Mercado Livre e
// poderia desligar o tópico do app do cliente.
func (s *Servico) receberNotificacao(w http.ResponseWriter, r *http.Request) {
	defer w.WriteHeader(http.StatusOK)
	conta, err := uuid.Parse(r.PathValue("conta"))
	if err != nil {
		return
	}
	corpo, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return
	}
	var n notificacaoDoML
	if json.Unmarshal(corpo, &n) != nil || n.Resource == "" || n.Topic == "" || n.UserID == 0 {
		s.log.InfoContext(r.Context(), "notificação do Mercado Livre ilegível; ignorada", "conta", conta)
		return
	}
	if err := s.q().AnotarNotificacao(r.Context(), banco.AnotarNotificacaoParams{
		AccountID: conta, SellerID: n.UserID, Topico: n.Topic, Recurso: n.Resource,
		RecebidaMl: n.Received, Origem: "webhook",
	}); err != nil {
		// Conta que não existe (FK) ou banco fora: o Mercado Livre reentrega,
		// e a reconciliação busca o que ficou para trás.
		s.log.WarnContext(r.Context(), "notificação do Mercado Livre não anotada", "conta", conta, "topico", n.Topic, "err", err)
	}
}

// tratadorDeTopico processa uma notificação de um tópico. Devolve o status
// final ("processada" ou "descartada") e o motivo, ou erro para tentar de novo.
type tratadorDeTopico func(ctx context.Context, n banco.Notificacao, c banco.Conexao) (status, motivo string, err error)

// tratadores são os tópicos que esta versão trata.
func (s *Servico) tratadores() map[string]tratadorDeTopico {
	return map[string]tratadorDeTopico{
		"questions": s.tratarPergunta,
		"messages":  s.tratarMensagem,
		"orders_v2": s.tratarPedido,
		"items":     s.tratarAnuncio,
	}
}

// processarNotificacoes pega um lote da caixa de entrada e trata cada uma.
func (s *Servico) processarNotificacoes(ctx context.Context) (processadas int) {
	lote, err := s.q().ReservarNotificacoes(ctx, banco.ReservarNotificacoesParams{PrazoSegundos: 120, Limite: 50})
	if err != nil {
		s.log.WarnContext(ctx, "não consegui ler a caixa de entrada", "err", err)
		return 0
	}
	tratadores := s.tratadores()
	for _, n := range lote {
		status, motivo, err := s.processarNotificacao(ctx, tratadores, n)
		if err != nil {
			proxima := s.agora().Add(esperaDepois(n.Tentativas))
			s.log.WarnContext(ctx, "notificação do Mercado Livre não processada; tenta de novo", "notificacao", n.ID,
				"topico", n.Topico, "recurso", n.Recurso, "tentativas", n.Tentativas+1, "err", err)
			_ = s.q().AdiarNotificacao(ctx, banco.AdiarNotificacaoParams{
				ID: n.ID, Erro: err.Error(), ProximaEm: pgtype.Timestamptz{Time: proxima, Valid: true},
			})
			continue
		}
		_ = s.q().ConcluirNotificacao(ctx, banco.ConcluirNotificacaoParams{ID: n.ID, Status: status, Erro: motivo})
		processadas++
	}
	return processadas
}

func (s *Servico) processarNotificacao(ctx context.Context, tratadores map[string]tratadorDeTopico, n banco.Notificacao) (string, string, error) {
	c, err := s.q().ConexaoDoVendedor(ctx, banco.ConexaoDoVendedorParams{AccountID: n.AccountID, SellerID: n.SellerID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "descartada", "vendedor " + strconv.FormatInt(n.SellerID, 10) + " não está conectado nesta conta", nil
	}
	if err != nil {
		return "", "", err
	}
	if c.Status != protocolo.ConexaoConectada {
		return "descartada", "a conexão do vendedor está " + c.Status, nil
	}
	_ = s.q().MarcarUltimaNotificacao(ctx, banco.MarcarUltimaNotificacaoParams{AccountID: n.AccountID, SellerID: n.SellerID})
	tratar, ok := tratadores[n.Topico]
	if !ok {
		return "descartada", fmt.Sprintf("o tópico %q não é tratado nesta versão", n.Topico), nil
	}
	return tratar(ctx, n, c)
}

func pgTempo(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
