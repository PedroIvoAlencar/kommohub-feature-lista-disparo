// Package redis abre a conexão e concentra os usos não triviais do Redis.
//
// O Redis aqui não é cache. Ele carrega sete funções (§4.2 do plano) e três
// delas moram neste arquivo por serem primitivas do pipeline de IA: a
// idempotência dos webhooks, o debounce por conversa e os locks de turno.
package redis

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-redsync/redsync/v4"
	redsyncpool "github.com/go-redsync/redsync/v4/redis/goredis/v9"
	"github.com/redis/go-redis/v9"
)

// Client agrupa o cliente cru e o gerenciador de locks.
type Client struct {
	redis.UniversalClient
	sync *redsync.Redsync
}

// Connect abre a conexão e confere que o Redis responde.
func Connect(ctx context.Context, addr string, db int) (*Client, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:            addr,
		DB:              db,
		MaxRetries:      3,
		MinRetryBackoff: 20 * time.Millisecond,
		MaxRetryBackoff: 500 * time.Millisecond,
		PoolSize:        20,
	})

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis não respondeu: %w", err)
	}

	return &Client{
		UniversalClient: rdb,
		sync:            redsync.New(redsyncpool.NewPool(rdb)),
	}, nil
}

// ---------------------------------------------------------------- idempotência

// ErrJaProcessado indica que a mensagem já entrou antes.
var ErrJaProcessado = errors.New("evento já processado")

// MarcarProcessado registra o id externo de um evento e devolve ErrJaProcessado
// se ele já tiver sido visto.
//
// Os dois fornecedores reentregam webhooks. Sem esta trava, uma reentrega do
// uazapi faz a IA responder o lead duas vezes — e é também o que torna seguro
// entregar em duplicidade durante o cutover (§12 do plano).
func (c *Client) MarcarProcessado(ctx context.Context, escopo, idExterno string, ttl time.Duration) error {
	ok, err := c.SetNX(ctx, fmt.Sprintf("seen:%s:%s", escopo, idExterno), 1, ttl).Result()
	if err != nil {
		return fmt.Errorf("registrando evento visto: %w", err)
	}
	if !ok {
		return ErrJaProcessado
	}
	return nil
}

// ---------------------------------------------------------------- debounce

// AvancarEpoca incrementa o contador de turnos de uma conversa e devolve o
// valor novo.
//
// O agente espera alguns segundos antes de responder, para não reagir a cada
// linha quando o lead digita três mensagens seguidas. A implementação ingênua
// — agendar um job e cancelar o anterior — é frágil num sistema distribuído.
// Aqui, cada mensagem nova avança a época e agenda um job carregando o número
// que viu. Quando o job acorda, compara: se a época mudou, alguém chegou depois
// dele e o turno é do outro. Ele simplesmente não faz nada.
func (c *Client) AvancarEpoca(ctx context.Context, conversaID string) (int64, error) {
	key := "debounce:" + conversaID
	n, err := c.Incr(ctx, key).Result()
	if err != nil {
		return 0, fmt.Errorf("avançando época da conversa: %w", err)
	}
	// A época só precisa sobreviver ao maior debounce configurável, com folga.
	c.Expire(ctx, key, time.Hour)
	return n, nil
}

// EpocaAtual devolve a época corrente da conversa.
func (c *Client) EpocaAtual(ctx context.Context, conversaID string) (int64, error) {
	n, err := c.Get(ctx, "debounce:"+conversaID).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("lendo época da conversa: %w", err)
	}
	return n, nil
}

// TurnoAindaVale diz se o job que acordou ainda é o mais recente.
func (c *Client) TurnoAindaVale(ctx context.Context, conversaID string, epoca int64) (bool, error) {
	atual, err := c.EpocaAtual(ctx, conversaID)
	if err != nil {
		return false, err
	}
	return atual == epoca, nil
}

// ---------------------------------------------------------------- locks

// TravarConversa garante que só um turno de IA roda por conversa de cada vez.
// Sem isso, dois workers podem responder o mesmo lead em paralelo e duplicar
// as tool calls no Kommo.
func (c *Client) TravarConversa(ctx context.Context, conversaID string, ttl time.Duration) (*redsync.Mutex, error) {
	mu := c.sync.NewMutex(
		"lock:conv:"+conversaID,
		redsync.WithExpiry(ttl),
		redsync.WithTries(1), // não enfileira: se já há turno rodando, o novo desiste
	)
	if err := mu.LockContext(ctx); err != nil {
		return nil, fmt.Errorf("travando conversa %s: %w", conversaID, err)
	}
	return mu, nil
}

// Travar é o lock genérico, para jobs que não podem rodar concorrentes
// (tick de cadência, digest diário, importação do Kommo).
func (c *Client) Travar(ctx context.Context, nome string, ttl time.Duration) (*redsync.Mutex, error) {
	mu := c.sync.NewMutex("lock:"+nome, redsync.WithExpiry(ttl), redsync.WithTries(1))
	if err := mu.LockContext(ctx); err != nil {
		return nil, fmt.Errorf("travando %s: %w", nome, err)
	}
	return mu, nil
}
