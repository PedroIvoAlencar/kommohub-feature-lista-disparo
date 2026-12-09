// Package sse entrega os eventos de tempo real para o painel.
//
// O v1 não tem tempo real nenhum: o inbox só atualiza quando o usuário troca de
// conversa (lacuna 16 do plano). Aqui, qualquer parte do sistema — o webhook que
// recebeu uma mensagem, o turno da IA, o envio pelo painel — publica no hub, e
// ele reparte para todas as abas abertas daquela conta.
//
// O Redis é o fanout ENTRE tasks e continua opcional, como no resto da pilha:
// com ele, o publish vai por pub/sub e qualquer instância entrega; sem ele
// (modo solo, uma task de API), a entrega é direta aos inscritos do processo —
// que é exatamente onde todos estão.
//
// SSE e não WebSocket porque o tráfego é de mão única, o EventSource já
// reconecta sozinho, e um stream HTTP comum atravessa o ALB sem configuração
// especial além do timeout de escrita.
package sse

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Tipos de evento. O cliente registra um listener por tipo.
const (
	EventoMensagemCriada    = "message.created"
	EventoConversaAlterada  = "conversation.updated"
	EventoNotificacaoCriada = "notification.created"
	EventoStatusWhatsApp    = "whatsapp.status"
	EventoAutomacaoRodou    = "automation.run"
	EventoUsoAtualizado     = "usage.updated"
	// EventoImportacaoAtualizada: um lote de uma importação de planilha rodou.
	EventoImportacaoAtualizada = "lead_import.updated"
	// EventoIntegracaoAtualizada: uma conta conectada numa integração mudou de
	// estado (conectou, expirou, foi desconectada) ou a integração foi ligada.
	EventoIntegracaoAtualizada = "integration.updated"
)

// Evento é o que trafega até o navegador.
type Evento struct {
	Tipo  string          `json:"type"`
	Dados json.RawMessage `json:"data"`
	Em    time.Time       `json:"at"`
}

// Hub publica e distribui eventos por conta.
type Hub struct {
	rdb redis.UniversalClient
	log *slog.Logger

	mu         sync.RWMutex
	assinantes map[string]map[chan Evento]struct{} // accountID → conjunto de canais
}

// NewHub monta o hub. rdb pode ser nil — modo solo: sem fanout entre tasks,
// entrega direta aos inscritos deste processo.
func NewHub(rdb redis.UniversalClient, log *slog.Logger) *Hub {
	return &Hub{
		rdb:        rdb,
		log:        log,
		assinantes: make(map[string]map[chan Evento]struct{}),
	}
}

func canal(accountID string) string { return "events:" + accountID }

// Publicar envia um evento para todas as sessões abertas da conta. Com Redis,
// via pub/sub (qualquer task entrega); sem Redis, direto aos inscritos locais.
func (h *Hub) Publicar(ctx context.Context, accountID, tipo string, dados any) error {
	raw, err := json.Marshal(dados)
	if err != nil {
		return fmt.Errorf("serializando evento %s: %w", tipo, err)
	}
	ev := Evento{Tipo: tipo, Dados: raw, Em: time.Now()}

	if h.rdb == nil {
		h.entregar(accountID, ev)
		return nil
	}

	payload, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("serializando envelope do evento %s: %w", tipo, err)
	}
	if err := h.rdb.Publish(ctx, canal(accountID), payload).Err(); err != nil {
		return fmt.Errorf("publicando evento %s: %w", tipo, err)
	}
	return nil
}

// Escutar abre a assinatura no Redis para uma conta e repassa aos canais locais.
// Roda enquanto houver ao menos um assinante daquela conta nesta instância.
func (h *Hub) escutar(ctx context.Context, accountID string) {
	sub := h.rdb.Subscribe(ctx, canal(accountID))
	defer func() { _ = sub.Close() }()

	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-sub.Channel():
			if !ok {
				return
			}
			var ev Evento
			if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
				h.log.WarnContext(ctx, "evento malformado no canal", slog.String("account_id", accountID))
				continue
			}
			h.entregar(accountID, ev)
		}
	}
}

func (h *Hub) entregar(accountID string, ev Evento) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for ch := range h.assinantes[accountID] {
		select {
		case ch <- ev:
		default:
			// Cliente lento. Descartar o evento é melhor que travar o hub —
			// o painel reconcilia pelo TanStack Query na próxima interação.
		}
	}
}

func (h *Hub) inscrever(ctx context.Context, accountID string) chan Evento {
	ch := make(chan Evento, 32)

	h.mu.Lock()
	primeiro := len(h.assinantes[accountID]) == 0
	if primeiro {
		h.assinantes[accountID] = make(map[chan Evento]struct{})
	}
	h.assinantes[accountID][ch] = struct{}{}
	h.mu.Unlock()

	// A escuta do Redis só existe quando há Redis; no modo solo o Publicar já
	// entrega direto e uma goroutine de escuta seria pânico em rdb nil.
	if primeiro && h.rdb != nil {
		go h.escutar(context.WithoutCancel(ctx), accountID)
	}
	return ch
}

func (h *Hub) desinscrever(accountID string, ch chan Evento) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if set, ok := h.assinantes[accountID]; ok {
		delete(set, ch)
		if len(set) == 0 {
			delete(h.assinantes, accountID)
		}
	}
	close(ch)
}

// Handler atende GET /accounts/{id}/events.
// Quem chama já autenticou e conferiu que o usuário tem acesso à conta.
func (h *Hub) Handler(w http.ResponseWriter, r *http.Request, accountID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming não suportado", http.StatusInternalServerError)
		return
	}

	// O WriteTimeout do servidor (5min) é um teto absoluto por conexão — sem
	// limpar o deadline aqui, todo stream morre aos 5 minutos e o painel entra
	// num ciclo de reconexão+revalidação sem motivo.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Diz ao EventSource para esperar 3s antes de reconectar, em vez do padrão
	// de 3s do navegador variar entre implementações.
	_, _ = fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ch := h.inscrever(r.Context(), accountID)
	defer h.desinscrever(accountID, ch)

	// Um comentário periódico mantém a conexão viva através do ALB (idle de 60s
	// no default da pilha econômica) e de qualquer proxy no caminho. 15s é o
	// prometido no contrato.
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return

		case ev := <-ch:
			payload, err := json.Marshal(ev.Dados)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Tipo, payload)
			flusher.Flush()

		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
