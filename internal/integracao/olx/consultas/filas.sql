-- A caixa de entrada (o que os webhooks da OLX entregam) e a de saída
-- (eventos para o núcleo). A de saída é reivindicada com FOR UPDATE SKIP
-- LOCKED e um prazo: dois processos não pegam a mesma linha, e uma linha de
-- um processo que morreu volta para a fila quando o prazo vence.

-- AnotarEntrada é a resposta ao webhook: um insert e nada mais.
-- name: AnotarEntrada :exec
INSERT INTO integracao_olx.entradas (account_id, conexao_id, tipo, chave, corpo)
VALUES (@account_id, @conexao_id, @tipo, @chave, @corpo)
ON CONFLICT (conexao_id, tipo, chave) DO NOTHING;

-- PendenciasPorConexao é o diagnóstico que o painel mostra: o que espera, o
-- que falhou e a última entrega — tirada da própria caixa, para a resposta ao
-- webhook continuar sendo um insert só.
-- name: PendenciasPorConexao :many
SELECT conexao_id,
  count(*) FILTER (WHERE status = 'recebida')::int AS pendentes,
  count(*) FILTER (WHERE status = 'falhou')::int AS falhas,
  max(criada_em)::timestamptz AS ultima
FROM integracao_olx.entradas
WHERE account_id = @account_id
GROUP BY conexao_id;

-- EnfileirarEvento usa a hora do relógio, não a da transação: eventos
-- enfileirados juntos saem na ordem em que foram gravados.
-- name: EnfileirarEvento :exec
INSERT INTO integracao_olx.eventos_saida (id, account_id, evento, criado_em)
VALUES (@id, @account_id, @evento, clock_timestamp())
ON CONFLICT (id) DO NOTHING;

-- ReservarEventos pega, de cada conta, só o evento pendente MAIS ANTIGO: o
-- núcleo aplica o estado da conexão na ordem em que chega, e um evento que
-- falhou segura os seguintes da mesma conta até sair.
-- name: ReservarEventos :many
UPDATE integracao_olx.eventos_saida SET reservado_ate = now() + make_interval(secs => @prazo_segundos::int)
WHERE id IN (
  SELECT e.id FROM integracao_olx.eventos_saida e
  WHERE e.status = 'pendente' AND e.proxima_em <= now()
    AND (e.reservado_ate IS NULL OR e.reservado_ate < now())
    AND NOT EXISTS (
      SELECT 1 FROM integracao_olx.eventos_saida o
      WHERE o.account_id = e.account_id AND o.status = 'pendente'
        AND (o.criado_em, o.id) < (e.criado_em, e.id)
    )
  ORDER BY e.criado_em, e.id
  LIMIT @limite
  FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: MarcarEventoEntregue :exec
UPDATE integracao_olx.eventos_saida
SET status = 'entregue', entregue_em = now(), erro = '', reservado_ate = NULL
WHERE id = @id;

-- name: AdiarEvento :exec
UPDATE integracao_olx.eventos_saida
SET tentativas = tentativas + 1, erro = @erro, proxima_em = @proxima_em, reservado_ate = NULL
WHERE id = @id;

-- name: SoltarEvento :exec
UPDATE integracao_olx.eventos_saida SET reservado_ate = NULL WHERE id = @id;

-- name: RecusarEvento :exec
UPDATE integracao_olx.eventos_saida
SET status = 'recusado', erro = @erro, reservado_ate = NULL
WHERE id = @id;

-- O que já foi resolvido não precisa ficar: 30 dias bastam para investigar.
-- name: ExpurgarEntradas :execrows
DELETE FROM integracao_olx.entradas
WHERE status IN ('processada', 'descartada') AND criada_em < @antes;

-- name: ExpurgarEventos :execrows
DELETE FROM integracao_olx.eventos_saida
WHERE status IN ('entregue', 'recusado') AND criado_em < @antes;
