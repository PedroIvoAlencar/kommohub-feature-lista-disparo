-- Tenancy: organizações (agências), usuários e o ciclo de vida das credenciais
-- de sessão.
--
-- `memberships` mora em 00003, junto de `accounts`, porque referencia as duas
-- pontas e a tabela `accounts` só existe lá.
--
-- Corrige as lacunas 22 e 23 do v1: "esqueci minha senha" era decorativo (não
-- havia reset), não havia 2FA nem lockout, e o refresh não tinha rotação
-- rastreável.

-- +goose Up

-- ---------------------------------------------------------------- orgs

CREATE TABLE orgs (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (length(btrim(name)) > 0),
    plan       org_plan NOT NULL DEFAULT 'trial',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

COMMENT ON TABLE orgs IS
    'A agência. Uma org tem N usuários e N contas de clientes.';

CREATE TRIGGER orgs_set_updated_at
    BEFORE UPDATE ON orgs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- users

CREATE TABLE users (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          uuid NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    email           citext NOT NULL,
    password_hash   text NOT NULL,
    name            text NOT NULL,

    is_super_admin  boolean NOT NULL DEFAULT false,

    -- TOTP opcional (§9). Segredo cifrado, nunca em claro.
    mfa_secret_enc  bytea,
    mfa_enabled     boolean NOT NULL DEFAULT false,

    -- Lockout progressivo no login (lacuna 23). O rate limit por IP fica no
    -- Redis; isto aqui é a trava por identidade, que sobrevive a restart.
    failed_logins   integer NOT NULL DEFAULT 0 CHECK (failed_logins >= 0),
    locked_until    timestamptz,

    last_login_at   timestamptz,
    disabled_at     timestamptz,

    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT users_mfa_requires_secret
        CHECK (NOT mfa_enabled OR mfa_secret_enc IS NOT NULL)
);

-- O login é por e-mail sem informar a org, então o e-mail é único globalmente.
-- `citext` resolve o caso "Ricardo@..." vs "ricardo@..." sem lower() espalhado
-- pelas queries.
CREATE UNIQUE INDEX users_email_key ON users (email);
CREATE INDEX users_org_id_idx ON users (org_id);

-- O texto tem `$…$` no meio: envolvido para o goose não confundir com um
-- dollar-quote e partir o statement.
-- +goose StatementBegin
COMMENT ON COLUMN users.password_hash IS
    'argon2id no formato PHC: $argon2id$v=19$m=65536,t=3,p=4$<salt_b64>$<hash_b64>';
-- +goose StatementEnd
COMMENT ON COLUMN users.mfa_secret_enc IS
    'Segredo TOTP em AES-256-GCM (envelope encryption, DEK protegida pelo KMS).';

CREATE TRIGGER users_set_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- refresh_tokens

-- Refresh de 7 dias com rotação e detecção de reuso (§9). Guardamos só o
-- SHA-256 do token; o valor em claro só existe no cliente.
--
-- Detecção de reuso: todos os refreshes derivados de um mesmo login compartilham
-- `family_id`. Se chegar um token já revogado, a família inteira é revogada —
-- é o sinal clássico de token roubado. A revogação "quente" fica no Redis; esta
-- tabela é a fonte da verdade durável.
CREATE TABLE refresh_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    family_id    uuid NOT NULL,
    token_hash   bytea NOT NULL,
    issued_at    timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    revoked_at   timestamptz,
    replaced_by  uuid REFERENCES refresh_tokens (id) ON DELETE SET NULL,
    user_agent   text,
    ip           inet,

    CONSTRAINT refresh_tokens_expiry_after_issue CHECK (expires_at > issued_at)
);

CREATE UNIQUE INDEX refresh_tokens_hash_key ON refresh_tokens (token_hash);
CREATE INDEX refresh_tokens_user_idx   ON refresh_tokens (user_id, issued_at DESC);
CREATE INDEX refresh_tokens_family_idx ON refresh_tokens (family_id);
-- Varredura do job de limpeza: só o que ainda está vivo interessa.
CREATE INDEX refresh_tokens_expiry_idx ON refresh_tokens (expires_at)
    WHERE revoked_at IS NULL;

COMMENT ON COLUMN refresh_tokens.token_hash IS 'sha256(token) — o token em claro nunca é persistido.';

-- ---------------------------------------------------------------- password_resets

-- Lacuna 22: no v1 "Esqueci minha senha" não fazia nada. Token de uso único,
-- curto, hasheado, com o IP de origem registrado para o audit_log.
CREATE TABLE password_resets (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash   bytea NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    requested_ip inet,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX password_resets_hash_key ON password_resets (token_hash);
-- No máximo um pedido pendente por usuário: evita o spam de e-mails de reset.
-- Ao emitir um token novo a aplicação apaga o pendente anterior na mesma
-- transação (um pedido novo invalida o anterior, por definição).
CREATE UNIQUE INDEX password_resets_one_pending
    ON password_resets (user_id)
    WHERE used_at IS NULL;

-- +goose Down

DROP TABLE IF EXISTS password_resets;
DROP TABLE IF EXISTS refresh_tokens;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS orgs;
