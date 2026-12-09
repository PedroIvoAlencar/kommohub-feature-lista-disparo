-- Webhooks de entrada: registrar o evento e devolver o controle rápido.
-- O processamento de verdade é do worker (fase 4); aqui só autentica, grava e
-- responde 202.

-- RegistrarWebhookEventV1 grava o evento uma única vez. O UNIQUE
-- (source, external_id) faz a deduplicação direto no banco — a mesma garantia
-- que o plano descreve com SETNX, sem depender de Redis (produção roda sem).
-- Devolve o id quando inseriu; nada quando era duplicata.
-- name: RegistrarWebhookEventV1 :one
INSERT INTO webhook_events (account_id, source, external_id, payload)
VALUES (@account_id, @source, @external_id, @payload)
ON CONFLICT (source, external_id) DO NOTHING
RETURNING id;

-- TomarDisparoDeAutomacaoV1 reserva um disparo da URL de automação para quem
-- vai executá-lo e devolve o que foi registrado. A fila entrega ao menos uma
-- vez, então o mesmo evento pode chegar a dois processamentos; só um toma.
--
-- A reserva mora no próprio evento (tomado_em no payload, que é nosso: o
-- envelope rule_id + input) e vence em 30 minutos. Vencer é o que deixa um
-- processamento interrompido por redeploy ser retomado — processed continua
-- false até alguém terminar. Nada de lock segurando conexão: um lote do
-- Pipeline Digital com dezenas de disparos esgotaria o pool que as próprias
-- ações usam.
-- name: TomarDisparoDeAutomacaoV1 :one
UPDATE webhook_events
SET payload = jsonb_set(payload, '{tomado_em}', to_jsonb(now()))
WHERE account_id = @account_id AND source = 'hook' AND external_id = @external_id
  AND NOT processed
  AND (payload->>'tomado_em' IS NULL
       OR (payload->>'tomado_em')::timestamptz < now() - interval '30 minutes')
RETURNING payload;

-- BuscarAutomacaoPorIDV1 resolve o token do gatilho externo. É cross-tenant de
-- propósito: o token É a credencial, e a conta dona sai da própria regra.
-- name: BuscarAutomacaoPorIDV1 :one
SELECT * FROM automation_rules WHERE id = @id;
