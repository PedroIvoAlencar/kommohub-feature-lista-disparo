-- Resumos, auditoria e digest.

-- name: ListarResumosV1 :many
SELECT * FROM summaries
WHERE account_id = @account_id
  AND (@desde::timestamptz IS NULL OR created_at >= @desde)
  AND (@ate::timestamptz IS NULL OR created_at <= @ate)
ORDER BY created_at DESC
LIMIT @lim OFFSET @deslocamento;

-- name: ContarResumosV1 :one
SELECT count(*) FROM summaries
WHERE account_id = @account_id
  AND (@desde::timestamptz IS NULL OR created_at >= @desde)
  AND (@ate::timestamptz IS NULL OR created_at <= @ate);

-- name: BuscarDiretrizesV1 :one
SELECT audit_guidelines FROM accounts WHERE id = @id;

-- name: BuscarDigestConfigV1 :one
SELECT * FROM digest_config WHERE account_id = @account_id;

-- name: ListarDigestRecipientsV1 :many
SELECT * FROM digest_recipients WHERE account_id = @account_id ORDER BY created_at;

-- ============================ escrita ============================

-- name: SalvarDiretrizesV1 :exec
UPDATE accounts SET audit_guidelines = @audit_guidelines, updated_at = now() WHERE id = @id;

-- SalvarDigestConfigV1 faz upsert: a conta tem no máximo uma config de digest.
-- name: SalvarDigestConfigV1 :one
INSERT INTO digest_config (account_id, enabled, hour, report_sections, report_instruction)
VALUES (@account_id, @enabled, @hour, @report_sections, @report_instruction)
ON CONFLICT (account_id) DO UPDATE SET
    enabled = excluded.enabled,
    hour = excluded.hour,
    report_sections = excluded.report_sections,
    report_instruction = excluded.report_instruction
RETURNING *;

-- name: AdicionarDigestRecipientV1 :one
INSERT INTO digest_recipients (account_id, name, phone)
VALUES (@account_id, @name, @phone)
RETURNING *;

-- name: ExcluirDigestRecipientV1 :execrows
DELETE FROM digest_recipients WHERE id = @id AND account_id = @account_id;

-- ConversasComMensagemNoDiaV1 lista as conversas que tiveram mensagem no dia —
-- o recorte do "resumo do dia" pedido sob demanda. Devolve também se a conversa
-- JÁ tem resumo criado nesse mesmo dia, para o modo que só preenche o que falta.
-- name: ConversasComMensagemNoDiaV1 :many
SELECT c.id,
       -- "já tem resumo" é resumo que COBRE o dia, não resumo criado NAQUELE dia.
       -- A tabela não guarda a que dia o resumo se refere, mas guarda quando ele
       -- foi feito: um resumo criado depois da ÚLTIMA mensagem do dia já leu
       -- aquele dia inteiro. Perguntar pela data de criação (como antes) deixava
       -- de proteger dia passado — pedir "resumos do dia 8" hoje regerava tudo,
       -- pagando IA de novo.
       EXISTS (
         SELECT 1 FROM summaries s
         WHERE s.conversation_id = c.id AND s.account_id = c.account_id
           AND s.created_at >= (
             SELECT max(m2.created_at) FROM messages m2
             WHERE m2.conversation_id = c.id AND m2.account_id = c.account_id
               AND m2.created_at >= @inicio AND m2.created_at < @fim
           )
       ) AS ja_tem_resumo
FROM conversations c
WHERE c.account_id = @account_id
  AND EXISTS (
    SELECT 1 FROM messages m
    WHERE m.conversation_id = c.id AND m.account_id = c.account_id
      AND m.created_at >= @inicio AND m.created_at < @fim
  )
ORDER BY c.last_message_at DESC NULLS LAST;
