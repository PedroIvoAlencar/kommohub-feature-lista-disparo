package mercadolivre

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre/banco"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A saída para o núcleo. Todo evento é gravado em eventos_saida ANTES de
// alguém tentar entregá-lo: com o núcleo fora do ar (um deploy, uma queda), o
// evento espera aqui e sai quando ele volta. O núcleo deduplica pelo id, então
// entregar duas vezes não faz mal; perder um evento faria.

// enfileirar grava o evento na saída (dentro da transação de quem chama) e
// acorda o laço de entrega.
func (s *Servico) enfileirar(ctx context.Context, q *banco.Queries, ev protocolo.Evento) error {
	if err := ev.Validar(); err != nil {
		return fmt.Errorf("evento inválido para o núcleo: %w", err)
	}
	carga, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if err := q.EnfileirarEvento(ctx, banco.EnfileirarEventoParams{ID: ev.ID, AccountID: ev.ContaID, Evento: carga}); err != nil {
		return err
	}
	select {
	case s.acordarEntrega <- struct{}{}:
	default:
	}
	return nil
}

// esperaDepois é o intervalo até a próxima tentativa: dobra a cada falha, até
// uma hora. Não desiste nunca — o evento só sai da fila entregue ou recusado.
func esperaDepois(tentativas int32) time.Duration {
	if tentativas > 12 {
		return time.Hour
	}
	return min(time.Duration(1<<tentativas)*time.Second, time.Hour)
}

// entregarJa tenta entregar um evento agora, fora do laço. Falhou, fica para
// o laço — nada se perde.
func (s *Servico) entregarJa(ctx context.Context, id string) {
	s.entregarPendentes(ctx, id)
}

// entregarPendentes entrega o que está na fila. A reserva já traz só o
// evento mais antigo de cada conta (ver ReservarEventos): o estado da conexão
// chega ao núcleo na ordem em que aconteceu, e um evento que falhou segura os
// seguintes da mesma conta. so, quando informado, restringe a um evento.
func (s *Servico) entregarPendentes(ctx context.Context, so string) (resolvidos int) {
	eventos, err := s.q().ReservarEventos(ctx, banco.ReservarEventosParams{PrazoSegundos: 60, Limite: 50})
	if err != nil {
		s.log.WarnContext(ctx, "não consegui ler a fila de eventos", "err", err)
		return 0
	}
	for _, e := range eventos {
		if so != "" && e.ID != so {
			_ = s.q().SoltarEvento(ctx, e.ID)
			continue
		}
		if s.entregar(ctx, e) {
			resolvidos++
		}
	}
	return resolvidos
}

// entregar diz se o evento saiu da fila: entregue, ou recusado de vez.
// Adiado, continua nela e conta como pendente.
func (s *Servico) entregar(ctx context.Context, e banco.EventoSaida) (saiu bool) {
	var ev protocolo.Evento
	if err := json.Unmarshal(e.Evento, &ev); err != nil {
		_ = s.q().RecusarEvento(ctx, banco.RecusarEventoParams{ID: e.ID, Erro: "evento ilegível na fila: " + err.Error()})
		return true
	}
	err := s.nucleo.Fazer(ctx, http.MethodPost, protocolo.Rota(protocolo.RotaEventos, Slug), ev, nil)
	if err == nil {
		if err := s.q().MarcarEventoEntregue(ctx, e.ID); err != nil {
			s.log.WarnContext(ctx, "evento entregue mas não marcado (vai de novo; o núcleo deduplica)", "evento", e.ID, "err", err)
		}
		return true
	}
	// 400 é o núcleo dizendo que o evento não presta: repetir não muda isso.
	// 401 (assinatura), 404 (integração não configurada lá) e 5xx são
	// configuração ou queda — o evento espera a correção.
	var recusa *protocolo.Erro
	if errors.As(err, &recusa) && recusa.Status == http.StatusBadRequest {
		s.log.ErrorContext(ctx, "o núcleo recusou o evento", "evento", e.ID, "err", err)
		_ = s.q().RecusarEvento(ctx, banco.RecusarEventoParams{ID: e.ID, Erro: err.Error()})
		return true
	}
	proxima := s.agora().Add(esperaDepois(e.Tentativas))
	s.log.WarnContext(ctx, "o núcleo não recebeu o evento; fica na fila", "evento", e.ID,
		"tentativas", e.Tentativas+1, "proxima", proxima, "err", err)
	_ = s.q().AdiarEvento(ctx, banco.AdiarEventoParams{
		ID: e.ID, Erro: err.Error(), ProximaEm: pgtype.Timestamptz{Time: proxima, Valid: true},
	})
	return false
}
