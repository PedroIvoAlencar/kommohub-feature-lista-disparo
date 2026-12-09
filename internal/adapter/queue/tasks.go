// Package queue define o catálogo de jobs e o cliente para enfileirá-los.
//
// Todo trabalho que não cabe no tempo de um request vive aqui: o turno de IA,
// a importação do Kommo, o tick das cadências, o digest diário, a reauditoria em
// lote, a replicação entre contas e o expurgo de retenção.
//
// Regra que vale para todos: o job precisa ser idempotente. A fila garante
// entrega ao menos uma vez, e um redeploy no meio de um processamento faz o job
// rodar de novo.
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// Filas por prioridade. O asynq reparte a capacidade proporcionalmente aos
// pesos, então a crítica nunca fica presa atrás de um expurgo de retenção.
const (
	FilaCritica = "critica" // o lead está esperando resposta
	FilaPadrao  = "padrao"  // sincronizações, resumos, digest
	FilaBaixa   = "baixa"   // expurgo, reauditoria em lote, replicação
)

// Pesos usados pelo servidor asynq.
var Prioridades = map[string]int{
	FilaCritica: 6,
	FilaPadrao:  3,
	FilaBaixa:   1,
}

// Tipos de job.
const (
	TipoTurnoAgente       = "agente:turno"
	TipoTranscreverAudio  = "midia:transcrever"
	TipoEnviarMensagem    = "whatsapp:enviar"
	TipoSincronizarKommo  = "kommo:sync"
	TipoAvaliarAutomacoes = "automacao:avaliar"
	TipoExecutarAutomacao = "automacao:executar"
	TipoTickCadencia      = "cadencia:tick"
	TipoGerarResumo       = "resumo:gerar"
	TipoReauditar         = "resumo:reauditar"
	TipoDigestDiario      = "digest:enviar"
	TipoReplicarConfig    = "conta:replicar"
	TipoExpurgarRetencao  = "lgpd:expurgar"
	TipoVerificarWhatsApp = "whatsapp:verificar"
	TipoPublicarOutbox    = "outbox:publicar"
)

// ---------------------------------------------------------------- payloads

// TurnoAgente é o job central do produto: fazer a IA responder um lead.
type TurnoAgente struct {
	AccountID  uuid.UUID `json:"account_id"`
	ConversaID uuid.UUID `json:"conversation_id"`
	// Epoca é o contador de debounce vigente quando o job foi agendado.
	// Ao acordar, o worker compara com a época atual: se mudou, chegou mensagem
	// nova depois dele e outro job assumiu o turno. Este simplesmente sai.
	Epoca int64 `json:"epoch"`
}

type TranscreverAudio struct {
	AccountID  uuid.UUID `json:"account_id"`
	MensagemID uuid.UUID `json:"message_id"`
	MediaKey   string    `json:"media_key"`
}

type EnviarMensagem struct {
	AccountID  uuid.UUID `json:"account_id"`
	ConversaID uuid.UUID `json:"conversation_id"`
	Texto      string    `json:"text"`
	// Origem distingue quem pediu o envio. A automação de "mensagem enviada"
	// ignora envios de automação e de cadência — sem isso, uma regra que responde
	// a mensagens enviadas dispara a si mesma em loop.
	Origem string `json:"origin"` // agente | painel | automacao | cadencia
}

type SincronizarKommo struct {
	AccountID uuid.UUID `json:"account_id"`
	// Aplicar diferencia importar (puxar do Kommo) de aplicar (empurrar).
	Aplicar bool `json:"apply"`
}

type AvaliarAutomacoes struct {
	AccountID  uuid.UUID       `json:"account_id"`
	Gatilho    string          `json:"trigger_type"`
	ConversaID uuid.UUID       `json:"conversation_id,omitempty"`
	Contexto   json.RawMessage `json:"context,omitempty"`
}

type ExecutarAutomacao struct {
	AccountID   uuid.UUID `json:"account_id"`
	AutomacaoID uuid.UUID `json:"automation_id"`
	ConversaID  uuid.UUID `json:"conversation_id,omitempty"`
}

type PorConta struct {
	AccountID uuid.UUID `json:"account_id"`
}

type GerarResumo struct {
	AccountID  uuid.UUID `json:"account_id"`
	ConversaID uuid.UUID `json:"conversation_id"`
}

type ReplicarConfig struct {
	OrigemID uuid.UUID   `json:"source_account_id"`
	Destinos []uuid.UUID `json:"target_account_ids"`
	Partes   []string    `json:"parts"`
}

// ---------------------------------------------------------------- cliente

// Client enfileira jobs.
type Client struct{ c *asynq.Client }

func NewClient(redisAddr string, db int) *Client {
	return &Client{c: asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr, DB: db})}
}

func (c *Client) Close() error { return c.c.Close() }

// AgendarTurno agenda o turno do agente respeitando o debounce da conta.
//
// O TaskID fixo por conversa é deliberado: se já houver um turno agendado e não
// processado, o asynq recusa o duplicado. A época no payload resolve o resto —
// o job que sobrar sabe se ainda é o mais recente.
func (c *Client) AgendarTurno(ctx context.Context, p TurnoAgente, debounce time.Duration) error {
	payload, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("serializando turno do agente: %w", err)
	}

	_, err = c.c.EnqueueContext(ctx,
		asynq.NewTask(TipoTurnoAgente, payload),
		asynq.Queue(FilaCritica),
		asynq.TaskID(fmt.Sprintf("turno:%s:%d", p.ConversaID, p.Epoca)),
		asynq.ProcessIn(debounce),
		asynq.MaxRetry(3),
		asynq.Timeout(2*time.Minute),
		asynq.Retention(24*time.Hour),
	)
	if err != nil && !isDuplicado(err) {
		return fmt.Errorf("agendando turno do agente: %w", err)
	}
	return nil
}

// Enfileirar publica um job qualquer.
func (c *Client) Enfileirar(ctx context.Context, tipo string, payload any, opts ...asynq.Option) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("serializando job %s: %w", tipo, err)
	}

	if len(opts) == 0 {
		opts = []asynq.Option{asynq.Queue(FilaPadrao), asynq.MaxRetry(5)}
	}

	if _, err := c.c.EnqueueContext(ctx, asynq.NewTask(tipo, raw), opts...); err != nil && !isDuplicado(err) {
		return fmt.Errorf("enfileirando job %s: %w", tipo, err)
	}
	return nil
}

func isDuplicado(err error) bool {
	return err != nil && (asynq.ErrTaskIDConflict.Error() == err.Error() ||
		asynq.ErrDuplicateTask.Error() == err.Error())
}
