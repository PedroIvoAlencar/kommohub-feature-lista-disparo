// Package ratelimit implementa um token bucket distribuído sobre o Redis.
//
// Existe por um motivo concreto: o Kommo limita cerca de 7 requisições por
// segundo por conta. Com vários workers rodando em paralelo, cada um contando
// localmente, o limite estoura. O balde vive no Redis, então a contagem é uma só.
//
// O mesmo mecanismo protege a chave da OpenAI e o envio pelo WhatsApp — este
// último por um motivo diferente e mais sério: mandar rápido demais é o que
// derruba o número do cliente.
package ratelimit

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// O script roda inteiro dentro do Redis, o que torna a leitura, o cálculo da
// recarga e a escrita uma operação atômica. Sem isso, dois workers leem o mesmo
// saldo e ambos concluem que podem passar.
const tokenBucketScript = `
local key       = KEYS[1]
local rate      = tonumber(ARGV[1])   -- tokens por segundo
local capacity  = tonumber(ARGV[2])   -- tamanho do balde
local now       = tonumber(ARGV[3])   -- agora, em segundos com fração
local requested = tonumber(ARGV[4])

local bucket = redis.call('HMGET', key, 'tokens', 'ts')
local tokens = tonumber(bucket[1])
local ts     = tonumber(bucket[2])

if tokens == nil then
  tokens = capacity
  ts     = now
end

-- recarrega proporcionalmente ao tempo passado, sem ultrapassar a capacidade
local delta = math.max(0, now - ts)
tokens = math.min(capacity, tokens + delta * rate)

local allowed = 0
local wait    = 0

if tokens >= requested then
  tokens  = tokens - requested
  allowed = 1
else
  wait = (requested - tokens) / rate
end

redis.call('HSET', key, 'tokens', tokens, 'ts', now)
-- expira depois do tempo necessário para encher o balde do zero; um balde cheio
-- e parado é indistinguível de um que nunca existiu, então pode sumir.
redis.call('EXPIRE', key, math.ceil(capacity / rate) + 1)

return {allowed, tostring(wait)}
`

// Limiter concede permissão para chamar um serviço externo.
type Limiter struct {
	rdb    redis.UniversalClient
	script *redis.Script
}

func New(rdb redis.UniversalClient) *Limiter {
	return &Limiter{rdb: rdb, script: redis.NewScript(tokenBucketScript)}
}

// Rule descreve o limite de um serviço.
type Rule struct {
	// Rate é quantas operações por segundo em regime permanente.
	Rate float64
	// Burst é quantas cabem de uma vez depois de um período parado.
	Burst float64
}

// Regras conhecidas. Os números vêm do que cada fornecedor documenta, com uma
// margem de segurança — estourar o limite do Kommo custa um 429; estourar o do
// WhatsApp custa o número do cliente.
var (
	KommoPorConta    = Rule{Rate: 5, Burst: 10}
	OpenAIPorConta   = Rule{Rate: 10, Burst: 20}
	WhatsAppPorNumia = Rule{Rate: 1, Burst: 3}
)

// Allow tenta consumir um token. Devolve se passou e, quando não passa,
// quanto tempo falta para o próximo token ficar disponível.
//
// Um Limiter nil sempre libera. Isso não é descuido: sem Redis não há como
// coordenar a contagem entre instâncias, e é melhor a v2 replicar o sistema
// (que também não limita hoje) do que quebrar. O limite volta a valer quando o
// Redis entrar — é uma das melhorias da fase seguinte.
func (l *Limiter) Allow(ctx context.Context, key string, r Rule) (bool, time.Duration, error) {
	if l == nil {
		return true, 0, nil
	}

	now := float64(time.Now().UnixNano()) / float64(time.Second)

	res, err := l.script.Run(ctx, l.rdb, []string{"rl:" + key}, r.Rate, r.Burst, now, 1).Slice()
	if err != nil {
		return false, 0, fmt.Errorf("avaliando limite de %s: %w", key, err)
	}
	if len(res) != 2 {
		return false, 0, fmt.Errorf("resposta inesperada do limitador de %s", key)
	}

	allowed, _ := res[0].(int64)

	var wait time.Duration
	if s, ok := res[1].(string); ok {
		var secs float64
		if _, err := fmt.Sscanf(s, "%g", &secs); err == nil {
			wait = time.Duration(secs * float64(time.Second))
		}
	}

	return allowed == 1, wait, nil
}

// Wait bloqueia até haver token ou até o contexto acabar.
// É o que os jobs de sincronização usam: eles podem esperar, e esperar é
// melhor que tomar 429 e ter que reprocessar.
func (l *Limiter) Wait(ctx context.Context, key string, r Rule) error {
	if l == nil {
		return nil
	}
	for {
		ok, wait, err := l.Allow(ctx, key, r)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if wait <= 0 {
			wait = 50 * time.Millisecond
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
