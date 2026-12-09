-- Notificações, preferências, retenção e uso.

-- name: ListarNotificacoesV1 :many
SELECT * FROM notifications
WHERE account_id = @account_id
  AND (@filtrar_categoria::boolean = false OR category = @category)
ORDER BY created_at DESC LIMIT 200;

-- name: ContarNaoLidasV1 :one
SELECT count(*) FROM notifications WHERE account_id = @account_id AND read = false;

-- CriarNotificacaoV1 registra uma notificação na central do painel — é o que a
-- ação notificar_equipe grava.
-- name: CriarNotificacaoV1 :one
INSERT INTO notifications (account_id, event, category, level, title, body)
VALUES (@account_id, @event, @category, @level, @title, @body)
RETURNING *;

-- name: ListarPrefsV1 :many
SELECT * FROM notification_prefs WHERE account_id = @account_id;

-- name: BuscarRetencaoV1 :one
SELECT retention_days FROM accounts WHERE id = @id;

-- name: ListarCredsDaContaV1 :many
SELECT kind FROM credentials WHERE account_id = @account_id;

-- name: ListarSyncOpsV1 :many
SELECT * FROM sync_operations WHERE account_id = @account_id ORDER BY created_at DESC LIMIT 50;

-- MetricasOverviewV1 agrega os números do dashboard num período em dias.
-- name: MetricasOverviewV1 :one
SELECT
  -- Lead importado que ainda não escreveu não é conversa: não conta.
  (SELECT count(*) FROM conversations c WHERE c.account_id = @account_id
     AND c.last_message_at >= now() - (@dias::int || ' days')::interval
     AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL)) AS conversas,
  (SELECT count(*) FROM messages m WHERE m.account_id = @account_id
     AND m.created_at >= now() - (@dias::int || ' days')::interval) AS mensagens,
  (SELECT count(*) FROM messages m WHERE m.account_id = @account_id AND m.author = 'ai'
     AND m.created_at >= now() - (@dias::int || ' days')::interval) AS respostas_ia,
  (SELECT count(*) FROM conversations c WHERE c.account_id = @account_id AND c.human = true
     AND c.last_message_at >= now() - (@dias::int || ' days')::interval
     AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL)) AS handoffs,
  (SELECT count(*) FROM summaries s WHERE s.account_id = @account_id
     AND s.created_at >= now() - (@dias::int || ' days')::interval) AS resumos,
  (SELECT count(*) FROM summaries s WHERE s.account_id = @account_id AND s.audit_status = 'alerta'
     AND s.created_at >= now() - (@dias::int || ' days')::interval) AS alertas,
  (SELECT count(*) FROM summaries s WHERE s.account_id = @account_id AND s.audit_status = 'violacao'
     AND s.created_at >= now() - (@dias::int || ' days')::interval) AS violacoes,
  (SELECT coalesce(sum(sent_count),0)::bigint FROM followup_cadences fc WHERE fc.account_id = @account_id) AS followups_enviados;

-- ============================ escrita ============================

-- name: SalvarRetencaoV1 :exec
UPDATE accounts SET retention_days = sqlc.narg('retention_days'), updated_at = now() WHERE id = @id;

-- name: MarcarNotificacaoLidaV1 :one
UPDATE notifications SET read = true WHERE id = @id AND account_id = @account_id RETURNING *;

-- name: MarcarTodasLidasV1 :execrows
UPDATE notifications SET read = true
WHERE account_id = @account_id AND read = false
  AND (@filtrar_categoria::boolean = false OR category = @category);

-- SalvarPrefV1 faz upsert de uma célula da matriz evento × canal.
-- name: SalvarPrefV1 :exec
INSERT INTO notification_prefs (account_id, user_id, event, channel, enabled)
VALUES (@account_id, @user_id, @event, @channel, @enabled)
ON CONFLICT (account_id, user_id, event, channel) DO UPDATE SET enabled = excluded.enabled;

-- ============================ replicação de config ============================
-- Copiar a configuração de uma conta molde para outras. Cada bloco tem seu
-- upsert/limpeza; o handler orquestra por conta de destino.

-- name: BuscarNomeContaV1 :one
SELECT name FROM accounts WHERE id = @id;

-- UpsertAgenteV1 copia a config do agente para o destino (uma por conta).
-- name: UpsertAgenteV1 :exec
INSERT INTO ai_agents
  (account_id, model, temperature, system_prompt, debounce_seconds, business_start,
   business_end, timezone, max_tool_calls, opt_out_words, active, current_version, tools)
VALUES
  (@account_id, @model, @temperature, @system_prompt, @debounce_seconds, @business_start,
   @business_end, @timezone, @max_tool_calls, @opt_out_words, @active, @current_version, @tools)
ON CONFLICT (account_id) DO UPDATE SET
  model = excluded.model, temperature = excluded.temperature,
  system_prompt = excluded.system_prompt, debounce_seconds = excluded.debounce_seconds,
  business_start = excluded.business_start, business_end = excluded.business_end,
  timezone = excluded.timezone, max_tool_calls = excluded.max_tool_calls,
  opt_out_words = excluded.opt_out_words, active = excluded.active,
  current_version = excluded.current_version, tools = excluded.tools, updated_at = now();

-- Limpezas por conta (usadas só quando overwrite=true).
-- name: ApagarAutomacoesDaContaV1 :exec
DELETE FROM automation_rules WHERE account_id = @account_id;

-- name: ApagarCamposDaContaV1 :exec
DELETE FROM custom_fields WHERE account_id = @account_id;

-- name: ApagarEtapasDaContaV1 :exec
DELETE FROM pipeline_stages WHERE account_id = @account_id;

-- name: ApagarFunisDaContaV1 :exec
DELETE FROM pipelines WHERE account_id = @account_id;

-- name: ApagarPassosDasCadenciasDaContaV1 :exec
DELETE FROM followup_steps WHERE cadence_id IN (SELECT id FROM followup_cadences WHERE account_id = @account_id);

-- name: ApagarEnrollmentsDasCadenciasDaContaV1 :exec
DELETE FROM followup_enrollments WHERE account_id = @account_id;

-- name: ApagarCadenciasDaContaV1 :exec
DELETE FROM followup_cadences WHERE account_id = @account_id;
