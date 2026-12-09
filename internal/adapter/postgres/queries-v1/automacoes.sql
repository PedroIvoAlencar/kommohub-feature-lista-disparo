-- Automações e seu histórico de execução.

-- name: ListarAutomacoesV1 :many
SELECT * FROM automation_rules WHERE account_id = @account_id ORDER BY sort, created_at;

-- name: BuscarAutomacaoV1 :one
SELECT * FROM automation_rules WHERE id = @id AND account_id = @account_id;

-- name: ListarRunsAutomacaoV1 :many
SELECT * FROM automation_runs
WHERE account_id = @account_id AND rule_id = @rule_id
ORDER BY created_at DESC LIMIT 100;

-- ============================ escrita ============================

-- name: CriarAutomacaoV1 :one
INSERT INTO automation_rules (account_id, name, trigger_type, trigger_desc, conditions, actions, active, sort)
VALUES (@account_id, @name, @trigger_type, @trigger_desc, @conditions, @actions, @active,
        (SELECT coalesce(max(sort)+1, 0) FROM automation_rules WHERE account_id = @account_id))
RETURNING *;

-- AtualizarAutomacaoV1 substitui a regra inteira (o contrato manda o objeto
-- completo, não um patch).
-- name: AtualizarAutomacaoV1 :one
UPDATE automation_rules SET
    name = @name, trigger_type = @trigger_type, trigger_desc = @trigger_desc,
    conditions = @conditions, actions = @actions, active = @active
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: AlternarAutomacaoV1 :one
UPDATE automation_rules SET active = @active WHERE id = @id AND account_id = @account_id RETURNING *;

-- name: ExcluirAutomacaoV1 :execrows
DELETE FROM automation_rules WHERE id = @id AND account_id = @account_id;

-- ============================ execução ============================

-- RegistrarRunAutomacaoV1 grava o resultado de uma execução no histórico da regra.
-- name: RegistrarRunAutomacaoV1 :exec
INSERT INTO automation_runs (account_id, rule_id, lead_label, result, ok)
VALUES (@account_id, @rule_id, @lead_label, @result, @ok);

-- name: IncrementarExecAutomacaoV1 :exec
UPDATE automation_rules SET exec_count = exec_count + 1
WHERE id = @id AND account_id = @account_id;

-- UltimoResumoDaConversaV1 é o contexto que a IA já calculou — intenção,
-- objeções, próximos passos, sentimento e auditoria — para as condições
-- `resumo_*`. Só o mais recente: um resumo velho descreve outra conversa.
-- name: UltimoResumoDaConversaV1 :one
SELECT * FROM summaries
WHERE account_id = @account_id AND conversation_id = @conversation_id
ORDER BY created_at DESC
LIMIT 1;
