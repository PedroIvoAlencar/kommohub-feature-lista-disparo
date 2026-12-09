-- Queries de autenticação.
--
-- Todas são cross-tenant por natureza (quem está logando ainda não tem conta
-- corrente), então rodam via postgres.InTx, não InTenantTx.

-- name: BuscarUsuarioPorEmail :one
SELECT * FROM users
WHERE email = @email AND disabled_at IS NULL;

-- name: BuscarUsuarioPorID :one
SELECT * FROM users
WHERE id = @id AND disabled_at IS NULL;

-- name: CriarUsuario :one
INSERT INTO users (org_id, email, password_hash, name, is_super_admin)
VALUES (@org_id, @email, @password_hash, @name, @is_super_admin)
RETURNING *;

-- name: AtualizarSenha :exec
UPDATE users
SET password_hash = @password_hash,
    failed_logins = 0,
    locked_until  = NULL
WHERE id = @id;

-- RegistrarLoginOk zera o contador de falhas. É também onde o rehash entra:
-- o login é a única hora em que a senha em claro existe para regravar o hash
-- com o custo atual.
-- name: RegistrarLoginOk :exec
UPDATE users
SET last_login_at = now(),
    failed_logins = 0,
    locked_until  = NULL
WHERE id = @id;

-- RegistrarLoginFalho aplica bloqueio progressivo: da quinta tentativa em
-- diante, cada falha tranca por um tempo que dobra, com teto de 30 minutos.
-- Devolve a linha atualizada para quem chama saber se travou.
-- name: RegistrarLoginFalho :one
UPDATE users
SET failed_logins = failed_logins + 1,
    locked_until = CASE
        WHEN failed_logins + 1 >= 5
        THEN now() + LEAST(
            INTERVAL '1 minute' * POWER(2, LEAST(failed_logins + 1 - 5, 5)),
            INTERVAL '30 minutes'
        )
        ELSE locked_until
    END
WHERE id = @id
RETURNING failed_logins, locked_until;

-- name: DefinirSegredoMFA :exec
UPDATE users
SET mfa_secret_enc = @mfa_secret_enc,
    mfa_enabled    = @mfa_enabled
WHERE id = @id;

-- ---------------------------------------------------------------- refresh

-- O id vem da aplicação, não do DEFAULT do banco: quem chama precisa conhecê-lo
-- antes do INSERT para depois apontar refresh_tokens.replaced_by para ele.
-- Deixar o banco gerar faria a rotação referenciar um id que não existe.
-- name: CriarRefreshToken :one
INSERT INTO refresh_tokens (id, user_id, family_id, token_hash, expires_at, user_agent, ip)
VALUES (@id, @user_id, @family_id, @token_hash, @expires_at, @user_agent, @ip)
RETURNING *;

-- name: BuscarRefreshTokenPorHash :one
SELECT * FROM refresh_tokens
WHERE token_hash = @token_hash;

-- RotacionarRefreshToken marca o token antigo como substituído.
-- name: RotacionarRefreshToken :exec
UPDATE refresh_tokens
SET revoked_at  = now(),
    replaced_by = @replaced_by
WHERE id = @id AND revoked_at IS NULL;

-- RevogarFamilia derruba toda a linhagem de um refresh token.
--
-- É a detecção de reuso: se alguém apresentar um token já rotacionado, ou o
-- token vazou ou o cliente está com uma cópia velha. Nos dois casos a resposta
-- certa é invalidar a família inteira e obrigar login novo — um atacante com o
-- token roubado perde o acesso junto.
-- name: RevogarFamilia :execrows
UPDATE refresh_tokens
SET revoked_at = now()
WHERE family_id = @family_id AND revoked_at IS NULL;

-- name: RevogarTokensDoUsuario :execrows
UPDATE refresh_tokens
SET revoked_at = now()
WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: ExpurgarRefreshTokensVencidos :execrows
DELETE FROM refresh_tokens
WHERE expires_at < now() - INTERVAL '30 days';

-- ---------------------------------------------------------------- reset de senha

-- InvalidarResetsPendentes roda antes de criar um novo.
-- O índice parcial password_resets_one_pending só admite um pendente por
-- usuário, então pedir um segundo link sem isto violaria a constraint.
-- name: InvalidarResetsPendentes :exec
UPDATE password_resets
SET used_at = now()
WHERE user_id = @user_id AND used_at IS NULL;

-- name: CriarResetDeSenha :one
INSERT INTO password_resets (user_id, token_hash, expires_at, requested_ip)
VALUES (@user_id, @token_hash, @expires_at, @requested_ip)
RETURNING *;

-- name: BuscarResetPorHash :one
SELECT * FROM password_resets
WHERE token_hash = @token_hash;

-- MarcarResetUsado devolve as linhas afetadas: zero significa que o link já
-- tinha sido usado, e quem chama precisa recusar em vez de trocar a senha.
-- name: MarcarResetUsado :execrows
UPDATE password_resets
SET used_at = now()
WHERE id = @id AND used_at IS NULL;
