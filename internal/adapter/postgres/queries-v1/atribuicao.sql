-- Responsável pelo lead e o rodízio que o distribui.
--
-- É o dono da oportunidade — quem trabalha o lead até o fim —, diferente de
-- conversations.human (o handoff, que só diz quem está respondendo agora).
-- Vive na conversa porque é ela que o painel lista; em conta com Kommo o dono
-- do card continua sendo o do CRM.

-- ListarElegiveisV1 são os membros que podem receber lead: admin e operator.
-- viewer fica de fora — quem só lê não atende. A ordem é estável (criação,
-- depois id) porque é ela que define a FILA do rodízio: fila que muda de ordem
-- a cada consulta faria o cursor pular gente.
-- name: ListarElegiveisV1 :many
SELECT u.id AS user_id, u.name, u.email, m.role,
       (SELECT count(*) FROM conversations c
        WHERE c.account_id = m.account_id AND c.assignee_user_id = u.id
          AND c.status <> 'encerrada') AS leads_abertos
FROM account_members m
JOIN users u ON u.id = m.user_id
WHERE m.account_id = @account_id AND m.role IN ('admin', 'operator')
ORDER BY m.created_at, u.id;

-- name: DefinirResponsavelV1 :one
UPDATE conversations SET assignee_user_id = @assignee_user_id
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: BuscarConfigAtribuicaoV1 :one
SELECT * FROM assignment_config WHERE account_id = @account_id;

-- SalvarConfigAtribuicaoV1 preserva o cursor do rodízio: mexer na configuração
-- não pode fazer a fila recomeçar do primeiro e dar dois leads seguidos a ele.
-- membros_do_rodizio NULL = todos os que recebem lead; lista = só essas pessoas.
-- name: SalvarConfigAtribuicaoV1 :one
INSERT INTO assignment_config (account_id, enabled, on_create, on_handoff, membros_do_rodizio)
VALUES (@account_id, @enabled, @on_create, @on_handoff, sqlc.narg(membros_do_rodizio)::uuid[])
ON CONFLICT (account_id) DO UPDATE
SET enabled = @enabled, on_create = @on_create, on_handoff = @on_handoff,
    membros_do_rodizio = sqlc.narg(membros_do_rodizio)::uuid[], updated_at = now()
RETURNING *;

-- AvancarCursorV1 grava quem acabou de receber. O próximo lead vai para quem
-- vem DEPOIS dele na fila — é o que faz o rodízio girar entre processos, sem
-- estado em memória.
-- name: AvancarCursorV1 :exec
INSERT INTO assignment_config (account_id, last_assignee_user_id)
VALUES (@account_id, @last_assignee_user_id)
ON CONFLICT (account_id) DO UPDATE
SET last_assignee_user_id = @last_assignee_user_id, updated_at = now();
