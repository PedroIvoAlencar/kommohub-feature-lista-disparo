-- Jobs de IA e de agendamento, rodados inline pelos endpoints RunX (produção
-- não tem Redis, então não há fila; o endpoint faz o trabalho e responde).

-- ---- follow-up tick ----

-- ListarInscricoesVencidasV1 traz as inscrições ativas cujo próximo passo já
-- venceu, com o que o tick precisa: o telefone da conversa, as flags da
-- cadência e se o lead escreveu depois de entrar nela.
--
-- "Escreveu" é qualquer mensagem de entrada depois da inscrição, por qualquer
-- canal: conferir aqui, e não na ingestão, cobre WhatsApp, Instagram e as
-- integrações de uma vez só.
-- name: ListarInscricoesVencidasV1 :many
SELECT e.*, c.business_hours_only, c.stop_on_reply, c.stop_on_stage, conv.phone AS conversa_phone,
  EXISTS (
    SELECT 1 FROM messages m
    WHERE m.conversation_id = e.conversation_id AND m.account_id = e.account_id
      AND m.direction = 'in' AND m.created_at > e.created_at
  ) AS lead_respondeu
FROM followup_enrollments e
JOIN followup_cadences c ON c.id = e.cadence_id
LEFT JOIN conversations conv ON conv.id = e.conversation_id
WHERE e.account_id = @account_id AND e.status = 'active' AND e.next_run_at <= now()
ORDER BY e.next_run_at
LIMIT 200;

-- name: AvancarEnrollmentV1 :exec
UPDATE followup_enrollments SET next_step = @next_step, next_run_at = @next_run_at
WHERE id = @id AND account_id = @account_id;

-- name: ConcluirEnrollmentV1 :exec
UPDATE followup_enrollments SET status = 'done', stop_reason = 'completed'
WHERE id = @id AND account_id = @account_id;

-- name: IncrementarEnviadosCadenciaV1 :exec
UPDATE followup_cadences SET sent_count = sent_count + 1 WHERE id = @id AND account_id = @account_id;

-- PararInscricaoAtivaV1 encerra a inscrição só se ela ainda está ativa: dois
-- ticks ao mesmo tempo não contam a mesma resposta duas vezes.
-- name: PararInscricaoAtivaV1 :execrows
UPDATE followup_enrollments SET status = 'stopped', stop_reason = @stop_reason
WHERE id = @id AND account_id = @account_id AND status = 'active';

-- name: IncrementarRespondidosCadenciaV1 :exec
UPDATE followup_cadences SET replied_count = replied_count + 1 WHERE id = @id AND account_id = @account_id;

-- MarcarEtapaDePartidaV1 grava a etapa em que o lead estava quando a cadência
-- começou a falar com ele. Só preenche a vazia: a primeira marca vale.
-- name: MarcarEtapaDePartidaV1 :exec
UPDATE followup_enrollments SET start_stage = @start_stage
WHERE id = @id AND account_id = @account_id AND start_stage = '';

-- ---- resumos (generate / reaudit) ----

-- name: InserirResumoV1 :one
INSERT INTO summaries
  (account_id, conversation_id, lead_label, intent, objections, next_steps, sentiment, via, audit_status, audit_notes)
VALUES
  (@account_id, @conversation_id, @lead_label, @intent, @objections, @next_steps, @sentiment, @via, @audit_status, @audit_notes)
RETURNING *;

-- name: ListarResumosDoPeriodoV1 :many
SELECT * FROM summaries
WHERE account_id = @account_id
  AND (@filtrar_desde::boolean = false OR created_at >= @desde)
  AND (@filtrar_ate::boolean = false OR created_at <= @ate)
ORDER BY created_at DESC
LIMIT 500;

-- name: AtualizarAuditoriaResumoV1 :exec
UPDATE summaries SET audit_status = @audit_status, audit_notes = @audit_notes
WHERE id = @id AND account_id = @account_id;

-- ---- digest ----

-- name: SalvarRelatorioDigestV1 :exec
UPDATE digest_config SET last_report = @last_report, last_run_at = now() WHERE account_id = @account_id;
