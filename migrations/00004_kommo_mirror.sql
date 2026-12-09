-- Espelho local do Kommo: funis, etapas, campos personalizados e tags.
--
-- Por que espelhar em vez de consultar o Kommo a cada request:
--   1. o rate limit do Kommo é ~7 req/s por conta (§13) — o painel e o pipeline
--      de IA estourariam isso sozinhos;
--   2. as automações precisam referenciar entidades por **id estável** (⚑
--      lacuna 11), e o id estável é o UUID daqui, não o `external_id` do Kommo;
--   3. o fluxo diff/apply exige um "antes" local para comparar.
--
-- Leads e contatos NÃO são espelhados: continuam sendo busca paginada em tempo
-- real no Kommo (§2.2), porque o volume não justifica e a defasagem seria pior
-- que a latência.
--
-- Toda tabela aqui carrega `account_id` — inclusive `stages`, que poderia
-- derivá-lo de `pipelines`. É denormalização deliberada: sem `account_id` na
-- linha não há RLS (00011), e o custo de manter é zero (a etapa nunca troca de
-- conta).

-- +goose Up

-- ---------------------------------------------------------------- pipelines

CREATE TABLE pipelines (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    external_id bigint,          -- id no Kommo. NULL enquanto sync_state='local'.
    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    sort        integer NOT NULL DEFAULT 0,
    is_main     boolean NOT NULL DEFAULT false,

    sync_state  sync_state NOT NULL DEFAULT 'local',
    sync_error  text,

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT pipelines_synced_needs_external_id
        CHECK (sync_state <> 'synced' OR external_id IS NOT NULL)
);

-- Idempotência do sync/import: reimportar não duplica (§2.2).
CREATE UNIQUE INDEX pipelines_account_external_key
    ON pipelines (account_id, external_id)
    WHERE external_id IS NOT NULL;

CREATE INDEX pipelines_account_sort_idx ON pipelines (account_id, sort, id);

CREATE TRIGGER pipelines_set_updated_at
    BEFORE UPDATE ON pipelines
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- stages

-- +goose StatementBegin
CREATE TABLE stages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  uuid NOT NULL REFERENCES accounts (id)  ON DELETE CASCADE,
    pipeline_id uuid NOT NULL REFERENCES pipelines (id) ON DELETE CASCADE,

    external_id bigint,
    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    color       text CHECK (color IS NULL OR color ~ '^#[0-9A-Fa-f]{6}$'),

    -- ⚑ Lacuna 2: no v1 o drag & drop reordenava só o estado local e nenhuma
    -- chamada de API era feita. Aqui `sort` é persistido; a UNIQUE é DEFERRABLE
    -- para que a reordenação em lote (um UPDATE por etapa, mesma transação)
    -- não esbarre em colisão intermediária.
    sort        integer NOT NULL DEFAULT 0,
    is_terminal boolean NOT NULL DEFAULT false,  -- ganho/perdido

    sync_state  sync_state NOT NULL DEFAULT 'local',
    sync_error  text,

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT stages_synced_needs_external_id
        CHECK (sync_state <> 'synced' OR external_id IS NOT NULL),
    CONSTRAINT stages_pipeline_sort_key
        UNIQUE (pipeline_id, sort) DEFERRABLE INITIALLY DEFERRED
);
-- +goose StatementEnd

CREATE UNIQUE INDEX stages_pipeline_external_key
    ON stages (pipeline_id, external_id)
    WHERE external_id IS NOT NULL;

CREATE INDEX stages_account_idx  ON stages (account_id);
CREATE INDEX stages_pipeline_idx ON stages (pipeline_id, sort);

CREATE TRIGGER stages_set_updated_at
    BEFORE UPDATE ON stages
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- custom_fields

CREATE TABLE custom_fields (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    entity      field_entity NOT NULL,
    external_id bigint,
    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    code        text,                        -- code do Kommo, quando existe

    -- ⚑ Lacuna 13: enum, não rótulo em português.
    field_type  field_type NOT NULL,

    -- Opções de select/multiselect: [{"external_id": 123, "value": "Google Ads"}]
    options     jsonb NOT NULL DEFAULT '[]',

    required    boolean NOT NULL DEFAULT false,
    sort        integer NOT NULL DEFAULT 0,

    -- O diferencial do produto (§2.4): a IA extrai o valor da conversa e grava
    -- no card. A instrução é o texto que entra no prompt de extração.
    ai_fill_enabled     boolean NOT NULL DEFAULT false,
    ai_fill_instruction text,

    sync_state  sync_state NOT NULL DEFAULT 'local',
    sync_error  text,

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT custom_fields_options_is_array
        CHECK (jsonb_typeof(options) = 'array'),
    -- select/multiselect sem opções é um campo que o Kommo rejeita.
    CONSTRAINT custom_fields_choices_need_options
        CHECK (field_type NOT IN ('select', 'multiselect') OR jsonb_array_length(options) > 0),
    CONSTRAINT custom_fields_ai_fill_needs_instruction
        CHECK (NOT ai_fill_enabled OR length(btrim(coalesce(ai_fill_instruction, ''))) > 0),
    CONSTRAINT custom_fields_synced_needs_external_id
        CHECK (sync_state <> 'synced' OR external_id IS NOT NULL)
);

-- Exigido pelo enunciado e pelo sync: (conta, entidade, id no Kommo) é único.
CREATE UNIQUE INDEX custom_fields_account_entity_external_key
    ON custom_fields (account_id, entity, external_id)
    WHERE external_id IS NOT NULL;

-- ⚑ Lacuna 14: no v1 os campos eram editados/excluídos por índice de array.
-- Aqui a identidade é o UUID; o índice abaixo é só para listar por entidade.
CREATE INDEX custom_fields_account_entity_idx
    ON custom_fields (account_id, entity, sort, id);

-- O montador de contexto do turno de IA pergunta exatamente isto: quais campos
-- desta conta a IA deve tentar preencher?
CREATE INDEX custom_fields_ai_fill_idx
    ON custom_fields (account_id, entity)
    WHERE ai_fill_enabled;

COMMENT ON COLUMN custom_fields.options IS
    'Array JSON de {"external_id": bigint|null, "value": text} para select/multiselect.';

CREATE TRIGGER custom_fields_set_updated_at
    BEFORE UPDATE ON custom_fields
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- tags

CREATE TABLE tags (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    external_id bigint,
    entity      field_entity NOT NULL DEFAULT 'lead',
    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    color       text,

    sync_state  sync_state NOT NULL DEFAULT 'local',

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX tags_account_entity_external_key
    ON tags (account_id, entity, external_id)
    WHERE external_id IS NOT NULL;

-- O Kommo trata tag por nome, case-insensitive.
CREATE UNIQUE INDEX tags_account_entity_name_key
    ON tags (account_id, entity, lower(name));

CREATE TRIGGER tags_set_updated_at
    BEFORE UPDATE ON tags
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down

DROP TABLE IF EXISTS tags;
DROP TABLE IF EXISTS custom_fields;
DROP TABLE IF EXISTS stages;
DROP TABLE IF EXISTS pipelines;
