-- Autenticação contra o schema de produção.
--
-- A tabela users tem sete colunas: id, email, name, password_hash,
-- is_super_admin, created_at, updated_at. Não há org_id, não há contabilidade
-- de login (failed_logins, locked_until, last_login_at) e não há MFA. O que
-- depende disso fica adiado — decisão 8.

-- name: BuscarUsuarioPorEmailV1 :one
SELECT * FROM users WHERE lower(email) = lower(@email);

-- name: BuscarUsuarioPorIDV1 :one
SELECT * FROM users WHERE id = @id;

-- name: AtualizarSenhaV1 :exec
UPDATE users SET password_hash = @password_hash, updated_at = now()
WHERE id = @id;

-- ---------------------------------------------------------------- gestão de acessos
-- Criação de acesso ao painel pelo super admin: cria o usuário (ou reusa por
-- e-mail) e vincula à conta com um papel. Chamam o super admin e o admin da
-- conta — este só sobre logins inteiramente sob sua administração
-- (AcessosForaDaAdministracaoV1). O schema não muda, é users + account_members.

-- name: CriarUsuarioV1 :one
INSERT INTO users (email, name, password_hash)
VALUES (@email, @name, @password_hash)
RETURNING *;

-- name: AdicionarMembroV1 :exec
INSERT INTO account_members (account_id, user_id, role)
VALUES (@account_id, @user_id, @role);

-- AcessosForaDaAdministracaoV1 conta as contas em que o usuário-alvo tem acesso
-- e quem pede NÃO é admin. Zero quer dizer que o login inteiro do alvo está sob
-- a administração de quem pede — só então ele pode vincular esse login a outra
-- conta ou trocar a senha dele. O login é global: a senha trocada numa conta é
-- a senha de todas as outras.
-- name: AcessosForaDaAdministracaoV1 :one
SELECT count(*) FROM account_members alvo
WHERE alvo.user_id = @alvo
  AND NOT EXISTS (
    SELECT 1 FROM account_members quem
    WHERE quem.account_id = alvo.account_id AND quem.user_id = @quem AND quem.role = 'admin'
  );

-- name: ExisteMembroV1 :one
SELECT EXISTS (
  SELECT 1 FROM account_members WHERE account_id = @account_id AND user_id = @user_id
);

-- name: BuscarMembroV1 :one
SELECT u.id AS user_id, u.name, u.email, m.role, u.is_super_admin, m.created_at
FROM account_members m JOIN users u ON u.id = m.user_id
WHERE m.account_id = @account_id AND m.user_id = @user_id;

-- name: ListarMembrosV1 :many
SELECT u.id AS user_id, u.name, u.email, m.role, u.is_super_admin, m.created_at
FROM account_members m JOIN users u ON u.id = m.user_id
WHERE m.account_id = @account_id
ORDER BY u.name;

-- name: AtualizarPapelMembroV1 :execrows
UPDATE account_members SET role = @role
WHERE account_id = @account_id AND user_id = @user_id;

-- name: RemoverMembroV1 :execrows
DELETE FROM account_members
WHERE account_id = @account_id AND user_id = @user_id;

-- ContarAdminsV1 sustenta a trava do último admin: rebaixar/remover o último
-- deixaria a conta sem quem administra.
-- name: ContarAdminsV1 :one
SELECT count(*) FROM account_members
WHERE account_id = @account_id AND role = 'admin';

-- ---------------------------------------------------------------- cadastro self-service
-- A organização é a cerca entre clientes pagantes. Sem ela, um cadastro público
-- entregaria a instalação inteira a quem se inscrevesse — ver docs/desenho-saas.md.

-- name: CriarOrgV1 :one
INSERT INTO orgs (name, plan, trial_ends_at)
VALUES (@name, @plan, @trial_ends_at)
RETURNING *;

-- name: BuscarOrgV1 :one
SELECT * FROM orgs WHERE id = @id;

-- CriarUsuarioDaOrgV1 nasce SEM is_super_admin: quem se cadastra administra a
-- própria organização, não a instalação. O default da coluna é false e não é
-- passado aqui de propósito — para não haver caminho de código que o ligue.
-- name: CriarUsuarioDaOrgV1 :one
INSERT INTO users (email, name, password_hash, org_id)
VALUES (lower(@email), @name, @password_hash, @org_id)
RETURNING *;

-- ExisteEmailV1 responde antes de abrir a transação do cadastro. A resposta
-- NUNCA chega ao navegador: users.email é único e o handler devolve a mesma
-- mensagem nos dois casos, senão a rota vira um oráculo de quem tem conta.
-- name: ExisteEmailV1 :one
SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower(@email));

-- name: DefinirOrgDoUsuarioV1 :execrows
UPDATE users SET org_id = @org_id, updated_at = now() WHERE id = @id;
