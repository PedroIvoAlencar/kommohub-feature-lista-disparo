-- Queries de contas e vínculos.
--
-- A listagem das contas de um usuário e a resolução do papel são cross-tenant
-- por definição — acontecem antes de existir conta corrente — então rodam via
-- postgres.InTx. O resto, depois de resolvida a conta, vai por InTenantTx.

-- ListarContasDoUsuario traz os agregados que a tela de contas mostra.
--
-- A v1 renderiza traço nas colunas de WhatsApp, IA e conversas do dia porque o
-- endpoint nunca devolveu esses dados (lacuna 05). Eles vêm daqui, em subquery
-- correlacionada: são poucos registros por usuário e o índice
-- conversations(account_id, last_message_at DESC) atende o filtro do dia.
-- name: ListarContasDoUsuario :many
SELECT
    a.*,
    m.role,
    COALESCE(ag.active, false) AS agent_active,
    (
        SELECT count(*)
        FROM conversations c
        WHERE c.account_id = a.id
          AND c.last_message_at >= date_trunc('day', now())
    ) AS conversations_today
FROM accounts a
JOIN memberships m ON m.account_id = a.id
LEFT JOIN agents ag ON ag.account_id = a.id
WHERE m.user_id = @user_id
  AND a.deleted_at IS NULL
ORDER BY a.name;

-- ListarTodasAsContasDaOrg é para o super admin, que enxerga a org inteira sem
-- precisar de vínculo conta a conta.
-- name: ListarTodasAsContasDaOrg :many
SELECT a.*, NULL::user_role AS role
FROM accounts a
WHERE a.org_id = @org_id
  AND a.deleted_at IS NULL
ORDER BY a.name;

-- name: BuscarConta :one
SELECT
    a.*,
    COALESCE(ag.active, false) AS agent_active,
    (
        SELECT count(*)
        FROM conversations c
        WHERE c.account_id = a.id
          AND c.last_message_at >= date_trunc('day', now())
    ) AS conversations_today
FROM accounts a
LEFT JOIN agents ag ON ag.account_id = a.id
WHERE a.id = @id
  AND a.deleted_at IS NULL;

-- ListarPapeisDoUsuario alimenta GET /me/permissions, para a interface esconder
-- o que o perfil não pode fazer em vez de tentar e tratar o 403 (lacuna 24).
-- name: ListarPapeisDoUsuario :many
SELECT m.account_id, m.role, a.name
FROM memberships m
JOIN accounts a ON a.id = m.account_id
WHERE m.user_id = @user_id
  AND a.deleted_at IS NULL
ORDER BY a.name;

-- BuscarPapelNaConta é o que o middleware de autorização chama a cada request.
-- O resultado é cacheado no Redis; a query em si precisa ser barata.
-- name: BuscarPapelNaConta :one
SELECT m.role, a.org_id
FROM memberships m
JOIN accounts a ON a.id = m.account_id
WHERE m.user_id = @user_id
  AND m.account_id = @account_id
  AND a.deleted_at IS NULL;

-- name: CriarConta :one
INSERT INTO accounts (org_id, name, mode, subdomain, color, initials,
                      kommo_token_enc, kommo_token_hint, kommo_status)
VALUES (@org_id, @name, @mode, @subdomain, @color, @initials,
        @kommo_token_enc, @kommo_token_hint, @kommo_status)
RETURNING *;

-- name: CriarVinculo :exec
INSERT INTO memberships (user_id, account_id, role)
VALUES (@user_id, @account_id, @role)
ON CONFLICT (user_id, account_id) DO UPDATE SET role = EXCLUDED.role;

-- name: ListarVinculosDaConta :many
SELECT m.role, u.id, u.name, u.email
FROM memberships m
JOIN users u ON u.id = m.user_id
WHERE m.account_id = @account_id
ORDER BY u.name;

-- name: RemoverVinculo :execrows
DELETE FROM memberships
WHERE user_id = @user_id AND account_id = @account_id;

-- name: RenomearConta :one
UPDATE accounts SET name = @name, color = @color, initials = @initials
WHERE id = @id
RETURNING *;

-- ApagarConta marca a conta como apagada e devolve o painel na hora.
--
-- O expurgo real — conversas, mídias no S3, resumos — roda como job, porque
-- apagar de verdade pode levar minutos e o usuário não pode ficar esperando.
-- Enquanto isso a conta some de todas as leituras.
-- name: ApagarConta :execrows
UPDATE accounts SET deleted_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- ---------------------------------------------------------------- credenciais

-- GravarTokenKommo só é chamado depois de o token ter sido aceito pelo Kommo.
-- Guardar um token que o CRM recusa é o que produz a falha silenciosa da v1:
-- as escritas param, os seletores esvaziam e ninguém é avisado.
-- name: GravarTokenKommo :exec
UPDATE accounts
SET kommo_token_enc  = @kommo_token_enc,
    kommo_token_hint = @kommo_token_hint,
    kommo_status     = 'ok',
    kommo_checked_at = now()
WHERE id = @id;

-- name: MarcarStatusKommo :exec
UPDATE accounts
SET kommo_status = @kommo_status, kommo_checked_at = now()
WHERE id = @id;

-- name: MarcarSincronizada :exec
UPDATE accounts SET last_sync_at = now() WHERE id = @id;

-- name: BuscarConfiguracoes :one
SELECT * FROM account_settings WHERE account_id = @account_id;

-- name: GarantirConfiguracoes :one
INSERT INTO account_settings (account_id)
VALUES (@account_id)
ON CONFLICT (account_id) DO UPDATE SET account_id = EXCLUDED.account_id
RETURNING *;

-- name: GravarChaveOpenAI :exec
UPDATE account_settings
SET openai_key_enc = @openai_key_enc,
    openai_key_hint = @openai_key_hint,
    openai_source   = 'account'
WHERE account_id = @account_id;

-- name: GravarServidorUazapi :exec
UPDATE account_settings
SET uazapi_url                = @uazapi_url,
    uazapi_admin_token_enc    = COALESCE(@uazapi_admin_token_enc, uazapi_admin_token_enc),
    uazapi_instance_token_enc = COALESCE(@uazapi_instance_token_enc, uazapi_instance_token_enc)
WHERE account_id = @account_id;

-- name: DefinirRetencao :exec
UPDATE account_settings SET retention_days = @retention_days
WHERE account_id = @account_id;

-- name: DefinirOrcamento :exec
UPDATE account_settings SET monthly_budget_cents = @monthly_budget_cents
WHERE account_id = @account_id;
