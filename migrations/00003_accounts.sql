-- Contas de cliente, suas configurações e o vínculo usuário↔conta.
--
-- A conta é a unidade de isolamento do produto inteiro: `account_id` aparece em
-- toda tabela de domínio e é a coluna sobre a qual o RLS de 00011 opera.

-- +goose Up

-- ---------------------------------------------------------------- accounts

-- +goose StatementBegin
CREATE TABLE accounts (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         uuid NOT NULL REFERENCES orgs (id) ON DELETE RESTRICT,

    name           text NOT NULL CHECK (length(btrim(name)) > 0),

    -- `kommo` = subdomínio + token; `solo` = só WhatsApp, sem CRM (§2.1).
    mode           account_mode NOT NULL DEFAULT 'kommo',
    subdomain      text,

    kommo_status     kommo_status NOT NULL DEFAULT 'not_configured',
    kommo_token_enc  bytea,
    kommo_token_hint text,
    kommo_checked_at timestamptz,

    -- Token na URL do webhook de eventos do Kommo desta conta. Aleatório,
    -- rotacionável, e é o que autentica a origem junto do HMAC (§9).
    kommo_webhook_token text NOT NULL DEFAULT encode(gen_random_bytes(24), 'hex'),

    whatsapp_status     whatsapp_status NOT NULL DEFAULT 'disconnected',
    whatsapp_number     text,
    whatsapp_checked_at timestamptz,

    -- Identidade visual do seletor de contas.
    color          text NOT NULL DEFAULT '#2563EB' CHECK (color ~ '^#[0-9A-Fa-f]{6}$'),
    initials       text CHECK (initials IS NULL OR length(initials) BETWEEN 1 AND 3),

    last_sync_at   timestamptz,

    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    -- Soft delete: a exclusão real (com as mídias no S3) roda como job, para
    -- que o "apagar conta" do painel volte instantâneo e seja auditável.
    deleted_at     timestamptz,

    -- Modo `kommo` sem subdomínio é um registro impossível de sincronizar.
    CONSTRAINT accounts_kommo_needs_subdomain
        CHECK (mode <> 'kommo' OR subdomain IS NOT NULL)
);
-- +goose StatementEnd

-- Duas contas da mesma agência não podem apontar para o mesmo subdomínio do
-- Kommo. Parcial porque contas `solo` têm subdomain NULL.
CREATE UNIQUE INDEX accounts_org_subdomain_key
    ON accounts (org_id, subdomain)
    WHERE subdomain IS NOT NULL;

CREATE UNIQUE INDEX accounts_kommo_webhook_token_key ON accounts (kommo_webhook_token);
CREATE INDEX accounts_org_idx ON accounts (org_id) WHERE deleted_at IS NULL;

COMMENT ON COLUMN accounts.kommo_token_enc IS
    'Token de longa duração do Kommo, AES-256-GCM. Nunca sai da API — o cliente recebe kommo_token_hint.';

CREATE TRIGGER accounts_set_updated_at
    BEFORE UPDATE ON accounts
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- memberships

-- (user, account) → role. O middleware resolve isto e cacheia em Redis; a UI
-- recebe as permissões e esconde o que o papel não pode fazer, em vez de
-- tentar e tratar o 403 (lacuna 24).
CREATE TABLE memberships (
    user_id    uuid NOT NULL REFERENCES users (id)    ON DELETE CASCADE,
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    role       user_role NOT NULL DEFAULT 'operator',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    PRIMARY KEY (user_id, account_id)
);

CREATE INDEX memberships_account_idx ON memberships (account_id, role);

CREATE TRIGGER memberships_set_updated_at
    BEFORE UPDATE ON memberships
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- account_settings

-- 1:1 com accounts. Separada porque é payload pesado e raramente lido — o v1
-- chamava getSettings a cada troca de conta só para ler kommo_status
-- (lacuna 18); aqui esse campo mora em `accounts`, que é o que a lista carrega.
CREATE TABLE account_settings (
    account_id uuid PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,

    openai_key_enc  bytea,
    openai_key_hint text,
    openai_source   openai_key_source NOT NULL DEFAULT 'global',

    -- Servidor uazapi. Em servidor compartilhado o instance_token é obrigatório
    -- (§2.11) — daí o CHECK.
    uazapi_url                text,
    uazapi_admin_token_enc    bytea,
    uazapi_instance_token_enc bytea,
    uazapi_instance_id        text,

    -- Token na URL do webhook de entrada de mensagens desta conta.
    inbound_webhook_token text NOT NULL DEFAULT encode(gen_random_bytes(24), 'hex'),

    -- Retenção LGPD: 90/180/365 dias, ou NULL = manter tudo (§2.11).
    -- O expurgo é DROP PARTITION em `messages` (ver 00005).
    retention_days smallint CHECK (retention_days IN (90, 180, 365)),

    -- ⚑ Lacuna 8: orçamento mensal de OpenAI por conta, em centavos de USD.
    -- Cruzou o teto → o agente pausa e dispara `budget_exceeded`. O consumo é
    -- contabilizado em `ai_usage` (00010).
    monthly_budget_cents bigint CHECK (monthly_budget_cents IS NULL OR monthly_budget_cents > 0),

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT account_settings_uazapi_needs_url
        CHECK (
            (uazapi_admin_token_enc IS NULL AND uazapi_instance_token_enc IS NULL)
            OR uazapi_url IS NOT NULL
        ),
    CONSTRAINT account_settings_openai_account_key
        CHECK (openai_source <> 'account' OR openai_key_enc IS NOT NULL)
);

CREATE UNIQUE INDEX account_settings_inbound_token_key
    ON account_settings (inbound_webhook_token);

COMMENT ON TABLE account_settings IS
    'Segredos e políticas por conta. Todo campo _enc é AES-256-GCM com DEK do KMS.';
COMMENT ON COLUMN account_settings.retention_days IS
    'NULL = manter tudo. Caso contrário o expurgo derruba as partições de messages mais antigas.';

CREATE TRIGGER account_settings_set_updated_at
    BEFORE UPDATE ON account_settings
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down

DROP TABLE IF EXISTS account_settings;
DROP TABLE IF EXISTS memberships;
DROP TABLE IF EXISTS accounts;
