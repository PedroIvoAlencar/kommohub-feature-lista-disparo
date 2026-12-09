-- Cadências de follow-up, passos e inscrições.

-- name: ListarCadenciasV1 :many
SELECT * FROM followup_cadences WHERE account_id = @account_id ORDER BY created_at;

-- name: BuscarCadenciaV1 :one
SELECT * FROM followup_cadences WHERE id = @id AND account_id = @account_id;

-- name: ListarPassosCadenciaV1 :many
SELECT * FROM followup_steps WHERE cadence_id = @cadence_id ORDER BY sort;

-- name: ListarEnrollmentsV1 :many
SELECT e.*, c.name AS conversa_nome, c.phone AS conversa_phone
FROM followup_enrollments e
LEFT JOIN conversations c ON c.id = e.conversation_id
WHERE e.account_id = @account_id
  AND (@filtrar_cadencia::boolean = false OR e.cadence_id = @cadence_id)
ORDER BY e.created_at DESC LIMIT 200;

-- BuscarEnrollmentAtivoV1 sustenta a idempotência da inscrição: se já existe
-- uma ativa para a conversa naquela cadência, reusa em vez de duplicar.
-- name: BuscarEnrollmentAtivoV1 :one
SELECT * FROM followup_enrollments
WHERE account_id = @account_id AND cadence_id = @cadence_id
  AND conversation_id = @conversation_id AND status = 'active'
LIMIT 1;

-- name: CriarEnrollmentV1 :one
INSERT INTO followup_enrollments (account_id, cadence_id, conversation_id, lead_label, next_run_at)
VALUES (@account_id, @cadence_id, @conversation_id, @lead_label,
        coalesce(sqlc.narg('next_run_at')::timestamptz, now()))
RETURNING *;

-- ============================ escrita ============================

-- name: CriarCadenciaV1 :one
INSERT INTO followup_cadences (account_id, name, description, active, business_hours_only)
VALUES (@account_id, @name, @description, @active, @business_hours_only)
RETURNING *;

-- name: AtualizarCadenciaV1 :one
UPDATE followup_cadences SET
    name = coalesce(sqlc.narg('name'), name),
    description = coalesce(sqlc.narg('description'), description),
    active = coalesce(sqlc.narg('active'), active),
    business_hours_only = coalesce(sqlc.narg('business_hours_only'), business_hours_only)
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: ApagarPassosCadenciaV1 :exec
DELETE FROM followup_steps WHERE cadence_id = @cadence_id;

-- name: CriarPassoCadenciaV1 :exec
INSERT INTO followup_steps (cadence_id, sort, wait_label, wait_minutes, message_template)
VALUES (@cadence_id, @sort, @wait_label, @wait_minutes, @message_template);

-- name: ApagarEnrollmentsDaCadenciaV1 :exec
DELETE FROM followup_enrollments WHERE cadence_id = @cadence_id AND account_id = @account_id;

-- name: ExcluirCadenciaV1 :execrows
DELETE FROM followup_cadences WHERE id = @id AND account_id = @account_id;

-- PararEnrollmentV1 encerra uma inscrição manualmente.
-- name: PararEnrollmentV1 :one
UPDATE followup_enrollments SET status = 'stopped', stop_reason = @stop_reason
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- PararEnrollmentsDaConversaV1 é a ação parar_cadencia: encerra as inscrições
-- ativas da conversa — todas, ou só as de uma cadência quando o filtro vem.
-- name: PararEnrollmentsDaConversaV1 :execrows
UPDATE followup_enrollments SET status = 'stopped', stop_reason = @stop_reason
WHERE account_id = @account_id AND conversation_id = @conversation_id AND status = 'active'
  AND (@filtrar_cadencia::boolean = false OR cadence_id = @cadence_id);
