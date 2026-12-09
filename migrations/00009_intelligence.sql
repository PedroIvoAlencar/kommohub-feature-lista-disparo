-- Inteligência: resumos com auditoria, diretrizes da conta e digest diário.

-- +goose Up

-- ---------------------------------------------------------------- summaries

-- Um resumo é uma leitura da conversa num instante (§2.9). Não é 1:1 com a
-- conversa: a régua muda, o operador reaudita em lote, e o histórico de
-- avaliações é justamente o que mostra se o atendimento melhorou.
CREATE TABLE summaries (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id      uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,

    intent     text,
    -- text[] em vez de texto corrido: a UI lista em bullets e o filtro por
    -- objeção recorrente é uma agregação sobre o array.
    objections text[] NOT NULL DEFAULT '{}',
    next_steps text[] NOT NULL DEFAULT '{}',
    sentiment  sentiment,

    audit_status audit_status,
    audit_notes  text[] NOT NULL DEFAULT '{}',
    -- Snapshot das diretrizes usadas nesta auditoria. Sem isso, "por que essa
    -- conversa foi marcada como violação em março?" fica sem resposta depois
    -- que a régua mudou.
    audit_guidelines_snapshot text,

    model      text,
    tokens_in  integer CHECK (tokens_in  IS NULL OR tokens_in  >= 0),
    tokens_out integer CHECK (tokens_out IS NULL OR tokens_out >= 0),

    -- Marca a versão mais recente por conversa, para a listagem não precisar de
    -- DISTINCT ON. Mantida pela aplicação na mesma transação.
    is_current boolean NOT NULL DEFAULT true,

    created_at timestamptz NOT NULL DEFAULT now()
);

-- A listagem principal: resumos da conta por período, mais recentes primeiro.
CREATE INDEX summaries_account_created_idx ON summaries (account_id, created_at DESC);
CREATE INDEX summaries_conversation_idx    ON summaries (conversation_id, created_at DESC);

-- Filtro por resultado da auditoria — a tela abre justamente em "violação".
CREATE INDEX summaries_account_audit_idx
    ON summaries (account_id, audit_status, created_at DESC)
    WHERE audit_status IS NOT NULL;

-- Um resumo corrente por conversa.
CREATE UNIQUE INDEX summaries_one_current_per_conversation
    ON summaries (conversation_id)
    WHERE is_current;

-- ---------------------------------------------------------------- audit_guidelines

-- A régua da conta, texto livre. 1:1 com a conta.
CREATE TABLE audit_guidelines (
    account_id uuid PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,
    guidelines text NOT NULL DEFAULT '',
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TRIGGER audit_guidelines_set_updated_at
    BEFORE UPDATE ON audit_guidelines
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- digest_config

-- Digest diário por WhatsApp (§2.9). 1:1 com a conta.
CREATE TABLE digest_config (
    account_id uuid PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,

    enabled  boolean  NOT NULL DEFAULT false,
    hour     smallint NOT NULL DEFAULT 19 CHECK (hour BETWEEN 0 AND 23),
    timezone text     NOT NULL DEFAULT 'America/Sao_Paulo',

    -- Seções ligáveis. Objeto e não array para o toggle ser idempotente e a
    -- adição de uma seção nova não exigir migration.
    sections jsonb NOT NULL DEFAULT
        '{"numbers": true, "sentiment": true, "audit": true, "highlights": true, "ops_alerts": true}',
    -- Orientação livre que entra no prompt de geração do relatório.
    instruction text,

    last_run_at timestamptz,
    last_report text,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT digest_config_sections_is_object
        CHECK (jsonb_typeof(sections) = 'object')
);

COMMENT ON COLUMN digest_config.sections IS
    'Objeto de flags: numbers, sentiment, audit, highlights, ops_alerts.';

-- O scheduler acorda de hora em hora e pergunta: quais contas mandam digest
-- agora? Parcial em `enabled` porque a maioria das contas não usa.
CREATE INDEX digest_config_due_idx ON digest_config (hour) WHERE enabled;

CREATE TRIGGER digest_config_set_updated_at
    BEFORE UPDATE ON digest_config
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- digest_recipients

-- +goose StatementBegin
CREATE TABLE digest_recipients (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    name   text NOT NULL CHECK (length(btrim(name)) > 0),
    phone  text NOT NULL CHECK (phone ~ '^\+?[0-9]{10,15}$'),
    active boolean NOT NULL DEFAULT true,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

CREATE UNIQUE INDEX digest_recipients_account_phone_key
    ON digest_recipients (account_id, phone);

CREATE TRIGGER digest_recipients_set_updated_at
    BEFORE UPDATE ON digest_recipients
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down

DROP TABLE IF EXISTS digest_recipients;
DROP TABLE IF EXISTS digest_config;
DROP TABLE IF EXISTS audit_guidelines;
DROP TABLE IF EXISTS summaries;
