-- O agente de IA: configuração, versionamento do prompt e registry de tools.
--
-- `agent_versions` vem antes de `agents` porque `agents.current_version_id`
-- aponta para lá.

-- +goose Up

-- ---------------------------------------------------------------- agent_versions

-- Versionamento do system prompt (§2.5): histórico com autor, nota e data, e
-- restauração. Restaurar não sobrescreve: cria uma versão nova com o corpo
-- antigo, para o histórico nunca perder um estado por onde o agente passou.
CREATE TABLE agent_versions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    version    integer NOT NULL CHECK (version > 0),
    note       text,
    -- NULL quando a versão foi criada por um job (replicação entre contas).
    author_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    body       text NOT NULL,

    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX agent_versions_account_version_key
    ON agent_versions (account_id, version);
CREATE INDEX agent_versions_account_created_idx
    ON agent_versions (account_id, created_at DESC);

-- ---------------------------------------------------------------- agents

CREATE TABLE agents (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    -- Toggle mestre: liga/desliga a IA na conta inteira.
    active      boolean NOT NULL DEFAULT false,

    -- Aba Comportamento (§2.5).
    model       text NOT NULL DEFAULT 'gpt-4o-mini',
    temperature numeric(3, 2) NOT NULL DEFAULT 0.30
                CHECK (temperature >= 0 AND temperature <= 2),
    -- Espera antes de responder: se o lead mandar 4 mensagens seguidas, a IA
    -- responde uma vez só, ao final.
    debounce_seconds integer NOT NULL DEFAULT 8
                CHECK (debounce_seconds BETWEEN 0 AND 600),
    max_tool_calls   integer NOT NULL DEFAULT 6
                CHECK (max_tool_calls BETWEEN 0 AND 30),

    -- ⚑ Lacuna 7: no v1 "Dias ativos" era o texto fixo "configurável em breve".
    -- 0 = domingo … 6 = sábado, seguindo `extract(dow)` do Postgres.
    business_start time NOT NULL DEFAULT '08:00',
    business_end   time NOT NULL DEFAULT '18:00',
    business_days  smallint[] NOT NULL DEFAULT ARRAY[1,2,3,4,5]::smallint[],
    timezone       text NOT NULL DEFAULT 'America/Sao_Paulo',

    -- Fora do horário a v2 agenda um job explícito para a abertura do próximo
    -- dia útil, em vez do "a IA agenda a resposta" opaco do v1 (§6).
    respond_outside_hours boolean NOT NULL DEFAULT false,

    -- Palavras que desligam a IA para aquele lead e gravam o consentimento de
    -- opt-out em conversations.opted_out_at.
    opt_out_words text[] NOT NULL DEFAULT ARRAY['parar', 'sair', 'descadastrar']::text[],

    system_prompt      text NOT NULL DEFAULT '',
    current_version_id uuid REFERENCES agent_versions (id) ON DELETE SET NULL,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT agents_business_window CHECK (business_start < business_end),
    CONSTRAINT agents_business_days_valid
        CHECK (business_days <@ ARRAY[0,1,2,3,4,5,6]::smallint[]
               AND array_length(business_days, 1) > 0)
);

-- Um agente por conta.
CREATE UNIQUE INDEX agents_account_key ON agents (account_id);

-- A guarda mais quente do pipeline: "o agente desta conta está ligado?".
CREATE INDEX agents_active_idx ON agents (account_id) WHERE active;

COMMENT ON COLUMN agents.system_prompt IS
    'Corpo em uso. Aceita as variáveis {{empresa}}, {{nome_lead}}, {{funil}}, {{etapa_atual}}, {{campos_pendentes}}.';
COMMENT ON COLUMN agents.business_days IS
    'Dias úteis, 0=domingo..6=sábado (compatível com extract(dow)). Implementa a lacuna 7.';

CREATE TRIGGER agents_set_updated_at
    BEFORE UPDATE ON agents
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- agent_tools

-- Registry de function calling por conta (§2.5). `description` é o texto que o
-- modelo lê — editá-lo é a alavanca mais barata de ajuste de comportamento, por
-- isso é campo de primeira classe e não constante no código.
-- Tool desligada não é sequer oferecida ao modelo.
-- +goose StatementBegin
CREATE TABLE agent_tools (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    name       text NOT NULL CHECK (name ~ '^[a-z][a-z0-9_]{2,63}$'),
    enabled    boolean NOT NULL DEFAULT true,

    description         text NOT NULL,
    -- O texto que veio do código, para o botão "restaurar padrão" e para o diff.
    default_description text NOT NULL,

    -- `writes = true` → a tool altera o Kommo ou dispara mensagem. O playground
    -- (§2.5) usa exatamente esta flag para mostrar o que *seria* executado sem
    -- executar.
    writes     boolean NOT NULL DEFAULT false,
    sort       integer NOT NULL DEFAULT 0,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

CREATE UNIQUE INDEX agent_tools_account_name_key ON agent_tools (account_id, name);
CREATE INDEX agent_tools_enabled_idx ON agent_tools (account_id, sort) WHERE enabled;

COMMENT ON COLUMN agent_tools.name IS
    'Nome da function exposta ao modelo. Precisa casar com o registry Go — o JSON Schema dos argumentos vive no código, não no banco.';

CREATE TRIGGER agent_tools_set_updated_at
    BEFORE UPDATE ON agent_tools
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down

DROP TABLE IF EXISTS agent_tools;
DROP TABLE IF EXISTS agents;
DROP TABLE IF EXISTS agent_versions;
