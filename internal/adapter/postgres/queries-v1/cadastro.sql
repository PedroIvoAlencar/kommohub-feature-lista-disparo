-- Cadastro de leads e contatos pelo painel.
--
-- Lead e contato são a mesma pessoa: uma conversa por telefone. As telas de
-- Leads e de Contatos leem esta mesma projeção; muda só o que cada uma mostra.
-- A origem vem de imported_leads (planilha ou cadastro); quem não tem linha lá
-- chegou pelo WhatsApp.

-- ListarLeadsV1: busca por nome, e-mail, @ ou dígitos do telefone; funil e
-- etapa por NOME (produção guarda texto — o handler traduz o id). Titular
-- anonimizado não é mais uma pessoa da lista: no WhatsApp ele fica sem
-- telefone; no Instagram, onde telefone vazio é o normal, o IGSID vira
-- "removido:".
-- name: ListarLeadsV1 :many
SELECT c.id, c.name, c.phone, c.email, c.funnel, c.stage, c.external_lead_id,
       c.assignee_user_id, coalesce(u.name, '')::text AS assignee_name,
       c.created_at, c.last_message_at,
       (CASE WHEN c.canal <> 'whatsapp' THEN c.canal ELSE coalesce(li.origin, 'whatsapp') END)::text AS origin,
       coalesce(li.conversation_id IS NOT NULL AND li.first_contact_at IS NULL, false)::boolean AS aguardando,
       EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id) AS tem_mensagens,
       -- A mesma regra de ConsentimentoDaConversaV1 (envios.sql).
       (CASE
    WHEN c.optout_em IS NOT NULL
         AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment' AND m.created_at > c.optout_em)
         AND (c.contato_autorizado_em IS NULL OR c.contato_autorizado_em <= c.optout_em)
      THEN 'opted_out'
    WHEN c.contato_autorizado_em IS NOT NULL
         OR EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment')
      THEN 'authorized'
    ELSE 'not_authorized'
  END)::text AS consentimento,
       (CASE
    WHEN c.contato_autorizado_origem <> '' THEN c.contato_autorizado_origem
    WHEN EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment') THEN 'conversa'
    ELSE ''
  END)::text AS consentimento_origem
FROM conversations c
LEFT JOIN users u ON u.id = c.assignee_user_id
LEFT JOIN imported_leads li ON li.conversation_id = c.id
WHERE c.account_id = @account_id
  AND (CASE WHEN c.canal = 'instagram' THEN c.instagram_usuario_id NOT LIKE 'removido:%'
            WHEN c.canal <> 'whatsapp' THEN c.integracao_usuario_id NOT LIKE 'removido:%'
            ELSE c.phone <> '' END)
  AND (@busca::text = '' OR c.name ILIKE '%' || @busca || '%' OR c.email ILIKE '%' || @busca || '%'
       OR c.instagram_usuario ILIKE '%' || ltrim(@busca, '@') || '%'
       OR c.integracao_usuario ILIKE '%' || @busca || '%'
       OR (@digitos::text <> '' AND c.phone LIKE '%' || @digitos || '%'))
  AND (@funil::text = '' OR c.funnel = @funil)
  AND (@etapa::text = '' OR c.stage = @etapa)
  AND (NOT @filtrar_responsavel::boolean OR c.assignee_user_id = @responsavel::uuid)
  AND (NOT @sem_responsavel::boolean OR c.assignee_user_id IS NULL)
  AND (@origem::text = '' OR (CASE WHEN c.canal <> 'whatsapp' THEN c.canal ELSE coalesce(li.origin, 'whatsapp') END) = @origem)
ORDER BY c.created_at DESC, c.id
LIMIT @lim OFFSET @deslocamento;

-- name: ContarLeadsV1 :one
SELECT count(*)
FROM conversations c
LEFT JOIN imported_leads li ON li.conversation_id = c.id
WHERE c.account_id = @account_id
  AND (CASE WHEN c.canal = 'instagram' THEN c.instagram_usuario_id NOT LIKE 'removido:%'
            WHEN c.canal <> 'whatsapp' THEN c.integracao_usuario_id NOT LIKE 'removido:%'
            ELSE c.phone <> '' END)
  AND (@busca::text = '' OR c.name ILIKE '%' || @busca || '%' OR c.email ILIKE '%' || @busca || '%'
       OR c.instagram_usuario ILIKE '%' || ltrim(@busca, '@') || '%'
       OR c.integracao_usuario ILIKE '%' || @busca || '%'
       OR (@digitos::text <> '' AND c.phone LIKE '%' || @digitos || '%'))
  AND (@funil::text = '' OR c.funnel = @funil)
  AND (@etapa::text = '' OR c.stage = @etapa)
  AND (NOT @filtrar_responsavel::boolean OR c.assignee_user_id = @responsavel::uuid)
  AND (NOT @sem_responsavel::boolean OR c.assignee_user_id IS NULL)
  AND (@origem::text = '' OR (CASE WHEN c.canal <> 'whatsapp' THEN c.canal ELSE coalesce(li.origin, 'whatsapp') END) = @origem);

-- name: BuscarLeadV1 :one
SELECT c.id, c.name, c.phone, c.email, c.funnel, c.stage, c.external_lead_id,
       c.assignee_user_id, coalesce(u.name, '')::text AS assignee_name,
       c.created_at, c.last_message_at,
       (CASE WHEN c.canal <> 'whatsapp' THEN c.canal ELSE coalesce(li.origin, 'whatsapp') END)::text AS origin,
       coalesce(li.conversation_id IS NOT NULL AND li.first_contact_at IS NULL, false)::boolean AS aguardando,
       EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id) AS tem_mensagens,
       -- A mesma regra de ConsentimentoDaConversaV1 (envios.sql).
       (CASE
    WHEN c.optout_em IS NOT NULL
         AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment' AND m.created_at > c.optout_em)
         AND (c.contato_autorizado_em IS NULL OR c.contato_autorizado_em <= c.optout_em)
      THEN 'opted_out'
    WHEN c.contato_autorizado_em IS NOT NULL
         OR EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment')
      THEN 'authorized'
    ELSE 'not_authorized'
  END)::text AS consentimento,
       (CASE
    WHEN c.contato_autorizado_origem <> '' THEN c.contato_autorizado_origem
    WHEN EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment') THEN 'conversa'
    ELSE ''
  END)::text AS consentimento_origem
FROM conversations c
LEFT JOIN users u ON u.id = c.assignee_user_id
LEFT JOIN imported_leads li ON li.conversation_id = c.id
WHERE c.id = @id AND c.account_id = @account_id;

-- AtualizarCadastroConversaV1 troca só o que veio (NULL mantém).
-- name: AtualizarCadastroConversaV1 :exec
UPDATE conversations SET
  name = coalesce(sqlc.narg('name')::text, name),
  email = coalesce(sqlc.narg('email')::text, email),
  phone = coalesce(sqlc.narg('phone')::text, phone)
WHERE id = @id AND account_id = @account_id;

-- name: ConversaTemMensagensV1 :one
SELECT EXISTS (SELECT 1 FROM messages WHERE conversation_id = @conversation_id AND account_id = @account_id);

-- LeadAguardandoV1: nasceu no painel (planilha ou cadastro) e ainda não
-- escreveu. Enquanto for verdade, nada vai ao Kommo — o card nasce, ou é
-- vinculado, no primeiro contato.
-- name: LeadAguardandoV1 :one
SELECT EXISTS (
  SELECT 1 FROM imported_leads
  WHERE conversation_id = @conversation_id AND account_id = @account_id AND first_contact_at IS NULL
);
