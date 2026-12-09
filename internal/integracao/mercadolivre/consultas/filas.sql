-- A caixa de entrada (notificações do Mercado Livre) e a de saída (eventos
-- para o núcleo). As duas são reivindicadas com FOR UPDATE SKIP LOCKED e um
-- prazo: dois processos não pegam a mesma linha, e uma linha de um processo
-- que morreu volta para a fila quando o prazo vence.

-- AnotarNotificacao é o ack: um insert e nada mais.
-- name: AnotarNotificacao :exec
INSERT INTO integracao_mercadolivre.notificacoes (account_id, seller_id, topico, recurso, recebida_ml, origem)
VALUES (@account_id, @seller_id, @topico, @recurso, @recebida_ml, @origem)
ON CONFLICT (account_id, topico, recurso, recebida_ml) DO NOTHING;

-- name: ReservarNotificacoes :many
UPDATE integracao_mercadolivre.notificacoes SET reservada_ate = now() + make_interval(secs => @prazo_segundos::int)
WHERE id IN (
  SELECT n.id FROM integracao_mercadolivre.notificacoes n
  WHERE n.status IN ('recebida', 'falhou') AND n.proxima_em <= now()
    AND (n.reservada_ate IS NULL OR n.reservada_ate < now())
  ORDER BY n.id
  LIMIT @limite
  FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: ConcluirNotificacao :exec
UPDATE integracao_mercadolivre.notificacoes
SET status = @status, erro = @erro, reservada_ate = NULL
WHERE id = @id;

-- name: AdiarNotificacao :exec
UPDATE integracao_mercadolivre.notificacoes
SET status = 'falhou', erro = @erro, tentativas = tentativas + 1,
    proxima_em = @proxima_em, reservada_ate = NULL
WHERE id = @id;

-- PendenciasPorVendedor é o diagnóstico que o painel mostra.
-- name: PendenciasPorVendedor :many
SELECT seller_id,
  count(*) FILTER (WHERE status = 'recebida')::int AS pendentes,
  count(*) FILTER (WHERE status = 'falhou')::int AS falhas
FROM integracao_mercadolivre.notificacoes
WHERE account_id = @account_id AND status IN ('recebida', 'falhou')
GROUP BY seller_id;

-- EnfileirarEvento usa a hora do relógio, não a da transação: eventos
-- enfileirados juntos (a pergunta e o seu encerramento) saem na ordem em que
-- foram gravados — com now() empatariam, e o desempate pelo id não é a ordem.
-- name: EnfileirarEvento :exec
INSERT INTO integracao_mercadolivre.eventos_saida (id, account_id, evento, criado_em)
VALUES (@id, @account_id, @evento, clock_timestamp())
ON CONFLICT (id) DO NOTHING;

-- ReservarEventos pega, de cada conta, só o evento pendente MAIS ANTIGO: o
-- núcleo aplica o estado da conexão na ordem em que chega, e um evento que
-- falhou segura os seguintes da mesma conta até sair. Contas diferentes não
-- se seguram.
-- name: ReservarEventos :many
UPDATE integracao_mercadolivre.eventos_saida SET reservado_ate = now() + make_interval(secs => @prazo_segundos::int)
WHERE id IN (
  SELECT e.id FROM integracao_mercadolivre.eventos_saida e
  WHERE e.status = 'pendente' AND e.proxima_em <= now()
    AND (e.reservado_ate IS NULL OR e.reservado_ate < now())
    AND NOT EXISTS (
      SELECT 1 FROM integracao_mercadolivre.eventos_saida o
      WHERE o.account_id = e.account_id AND o.status = 'pendente'
        AND (o.criado_em, o.id) < (e.criado_em, e.id)
    )
  ORDER BY e.criado_em, e.id
  LIMIT @limite
  FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: MarcarEventoEntregue :exec
UPDATE integracao_mercadolivre.eventos_saida
SET status = 'entregue', entregue_em = now(), erro = '', reservado_ate = NULL
WHERE id = @id;

-- name: AdiarEvento :exec
UPDATE integracao_mercadolivre.eventos_saida
SET tentativas = tentativas + 1, erro = @erro, proxima_em = @proxima_em, reservado_ate = NULL
WHERE id = @id;

-- name: SoltarEvento :exec
UPDATE integracao_mercadolivre.eventos_saida SET reservado_ate = NULL WHERE id = @id;

-- name: RecusarEvento :exec
UPDATE integracao_mercadolivre.eventos_saida
SET status = 'recusado', erro = @erro, reservado_ate = NULL
WHERE id = @id;

-- O que já foi resolvido não precisa ficar: 30 dias bastam para investigar.
-- name: ExpurgarNotificacoes :execrows
DELETE FROM integracao_mercadolivre.notificacoes
WHERE status IN ('processada', 'descartada') AND criada_em < @antes;

-- name: ExpurgarEventos :execrows
DELETE FROM integracao_mercadolivre.eventos_saida
WHERE status IN ('entregue', 'recusado') AND criado_em < @antes;
