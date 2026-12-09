-- Varredura de reconciliação: reaponta cada conversa para o card mais antigo do
-- telefone, corrigindo as que caíram numa cópia "Autolead". Paginada por id para
-- varrer contas grandes sem segurar o pool.

-- name: ListarConversasParaVarreduraV1 :many
-- Lead importado que ainda não escreveu não entra: não tem card por decisão
-- (nasce no primeiro contato), e procurá-lo no Kommo gastaria 3–6 chamadas
-- por lead importado.
SELECT id, phone, external_lead_id
FROM conversations c
WHERE c.account_id = @account_id AND c.id > @apos
  AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL)
ORDER BY c.id
LIMIT @lim;

-- ListarConversasNovasParaVarreduraV1 é a versão incremental: as conversas com
-- ATIVIDADE a partir de @desde — criadas ou com mensagem recente. É o que a
-- varredura agendada (a cada 10 min) usa, mantendo cada rodada minúscula e
-- gentil com o Kommo — varrer a base inteira a cada 10 min martelaria a API.
--
-- Atividade, e não só criação, de propósito: o lado Kommo muda DEPOIS da
-- conversa nascer (contato mesclado, card limpo), e uma conversa examinada uma
-- única vez no nascimento ficaria errada para sempre. Conversa ativa se
-- reexamina a cada rodada e se corrige quando o Kommo assenta.
-- name: ListarConversasNovasParaVarreduraV1 :many
SELECT id, phone, external_lead_id
FROM conversations c
WHERE c.account_id = @account_id
  AND (c.created_at >= @desde OR c.last_message_at >= @desde)
  AND c.id > @apos
  AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL)
ORDER BY c.id
LIMIT @lim;

-- AtualizarExternalLeadV1 é a ÚNICA escrita da varredura, e só roda com --gravar.
-- name: AtualizarExternalLeadV1 :exec
UPDATE conversations
SET external_lead_id = @external_lead_id
WHERE id = @id AND account_id = @account_id;

-- DiagnosticarTelefoneV1 acha as conversas de um telefone em TODAS as contas
-- (cross-tenant de propósito: é a ferramenta de diagnóstico do operador). O
-- sufixo casa as variantes de formato — com e sem o nono dígito, com e sem o 55.
-- name: DiagnosticarTelefoneV1 :many
SELECT c.id, c.account_id, a.name AS conta_nome, a.subdomain, c.phone, c.chat_id,
       c.external_lead_id, c.name, c.created_at
FROM conversations c
JOIN accounts a ON a.id = c.account_id
WHERE c.phone LIKE '%' || @sufixo::text
ORDER BY c.account_id, c.created_at;

-- ConversasAssumidasSemHumanoV1 lista as conversas que estão com humano mas em
-- que NINGUÉM humano falou dentro da janela. É a peneira da devolução em lote:
-- conversa em que um atendente está trabalhando agora fica de fora, porque
-- devolvê-la colocaria a IA respondendo por cima de gente.
-- name: ConversasAssumidasSemHumanoV1 :many
SELECT c.id, c.name, c.phone, c.last_message_at
FROM conversations c
WHERE c.human = true
  AND NOT EXISTS (
    SELECT 1 FROM messages m
    WHERE m.conversation_id = c.id
      AND m.author = 'human'
      AND m.created_at > now() - @janela::interval
  )
ORDER BY c.last_message_at DESC NULLS LAST;

-- DevolverConversaParaIAV1 é a LiberarConversaV1 sem o recorte por conta: a
-- devolução em lote roda como job de plataforma, varrendo todas as contas.
-- name: DevolverConversaParaIAV1 :exec
UPDATE conversations SET human = false, paused = false, status = 'ia' WHERE id = @id;
