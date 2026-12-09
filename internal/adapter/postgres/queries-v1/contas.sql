-- Queries contra o schema que está em produção.
--
-- Nomes de tabela e coluna são os do v1 e não se mexe neles: a decisão é
-- replicar o sistema primeiro (docs/decisoes.md, decisão 8). As diferenças de
-- vocabulário — account_members em vez de memberships, pipeline_stages em vez
-- de stages, cor/ini em português — ficam contidas aqui, e o domínio segue
-- falando a linguagem dele.

-- name: ListarContasDoUsuarioV1 :many
SELECT a.*, m.role
FROM accounts a
JOIN account_members m ON m.account_id = a.id
WHERE m.user_id = @user_id
ORDER BY a.name;

-- ListarTodasAsContasV1 é para o super admin. Em produção não existe a tabela
-- orgs: as contas são raiz, então "todas" quer dizer todas mesmo.
-- name: ListarTodasAsContasV1 :many
SELECT * FROM accounts ORDER BY name;

-- name: BuscarContaV1 :one
SELECT * FROM accounts WHERE id = @id;

-- name: BuscarPapelNaContaV1 :one
SELECT role FROM account_members
WHERE user_id = @user_id AND account_id = @account_id;

-- name: ListarPapeisDoUsuarioV1 :many
SELECT m.account_id, m.role, a.name
FROM account_members m
JOIN accounts a ON a.id = m.account_id
WHERE m.user_id = @user_id
ORDER BY a.name;

-- ContarConversasHojeV1 alimenta a coluna que a v1 mostra como traço.
-- name: ContarConversasHojeV1 :one
SELECT count(*) FROM conversations c
WHERE c.account_id = @account_id
  AND c.last_message_at >= date_trunc('day', now())
  AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL);

-- name: BuscarAgenteAtivoV1 :one
SELECT active FROM ai_agents WHERE account_id = @account_id;

-- name: CriarContaV1 :one
INSERT INTO accounts (name, subdomain, cor, ini)
VALUES (@name, @subdomain, @cor, @ini)
RETURNING *;

-- name: CriarVinculoV1 :exec
INSERT INTO account_members (user_id, account_id, role)
VALUES (@user_id, @account_id, @role)
ON CONFLICT (user_id, account_id) DO UPDATE SET role = EXCLUDED.role;

-- ApagarContaV1 é exclusão física: o schema de produção não tem deleted_at.
-- name: ApagarContaV1 :execrows
DELETE FROM accounts WHERE id = @id;

-- CriarContaDaOrgV1 é a criação com dono. A CriarContaV1 acima nasceu quando
-- accounts era raiz; esta é a que o cadastro usa, e é a que deve ser usada
-- daqui para frente — conta sem org fica fora da cerca.
-- name: CriarContaDaOrgV1 :one
INSERT INTO accounts (name, subdomain, cor, ini, org_id)
VALUES (@name, @subdomain, @cor, @ini, @org_id)
RETURNING *;

-- name: BuscarOrgDaContaV1 :one
SELECT org_id FROM accounts WHERE id = @id;
