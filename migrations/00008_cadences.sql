-- Cadências de follow-up: a sequência, os passos e as inscrições.
--
-- O modelo é o clássico de sequência: N passos com espera relativa ao anterior.
-- `enrollments.next_run_at` é o relógio; o tick do worker varre por ele.

-- +goose Up

-- ---------------------------------------------------------------- cadences

CREATE TABLE cadences (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    description text,
    active      boolean NOT NULL DEFAULT true,

    -- Condições de parada (§2.8). São flags e não uma expressão porque são
    -- exatamente estas quatro, e um DSL aqui seria complexidade sem demanda.
    stop_on_reply      boolean NOT NULL DEFAULT true,
    stop_on_stage      boolean NOT NULL DEFAULT true,
    stop_on_optout     boolean NOT NULL DEFAULT true,
    business_hours_only boolean NOT NULL DEFAULT true,

    -- Métricas do painel. Contadores denormalizados: o cálculo exato sairia de
    -- enrollments, mas a tela lista N cadências e não vale N agregações.
    sent_count    bigint NOT NULL DEFAULT 0 CHECK (sent_count >= 0),
    replied_count bigint NOT NULL DEFAULT 0 CHECK (replied_count >= 0),

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX cadences_account_idx ON cadences (account_id, created_at DESC);
CREATE UNIQUE INDEX cadences_account_name_key ON cadences (account_id, lower(name));

CREATE TRIGGER cadences_set_updated_at
    BEFORE UPDATE ON cadences
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- cadence_steps

CREATE TABLE cadence_steps (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    cadence_id uuid NOT NULL REFERENCES cadences (id) ON DELETE CASCADE,

    sort         integer NOT NULL CHECK (sort >= 0),
    -- Espera medida a partir da conclusão do passo anterior (ou da inscrição,
    -- no passo 0). Teto de 90 dias.
    wait_minutes integer NOT NULL DEFAULT 0
                 CHECK (wait_minutes BETWEEN 0 AND 129600),
    message_template text NOT NULL CHECK (length(btrim(message_template)) > 0),

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    -- DEFERRABLE porque reordenar passos é um UPDATE por linha na mesma
    -- transação, e a ordem intermediária colide.
    CONSTRAINT cadence_steps_cadence_sort_key
        UNIQUE (cadence_id, sort) DEFERRABLE INITIALLY DEFERRED
);

CREATE INDEX cadence_steps_cadence_idx ON cadence_steps (cadence_id, sort);
CREATE INDEX cadence_steps_account_idx ON cadence_steps (account_id);

COMMENT ON COLUMN cadence_steps.message_template IS
    'Aceita {{nome_lead}}, {{empresa}}, {{etapa_atual}} e {{campo:<uuid>}} para campos personalizados do Kommo (referência por ID — lacuna 11).';

CREATE TRIGGER cadence_steps_set_updated_at
    BEFORE UPDATE ON cadence_steps
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- enrollments

CREATE TABLE enrollments (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id      uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    cadence_id      uuid NOT NULL REFERENCES cadences (id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,

    status      enrollment_status NOT NULL DEFAULT 'active',
    -- Índice (sort) do próximo passo a executar.
    next_step   integer NOT NULL DEFAULT 0 CHECK (next_step >= 0),
    -- NULL quando não está mais ativa. É o relógio do tick.
    next_run_at timestamptz,
    stop_reason text,

    -- Quem inscreveu: NULL = automação, preenchido = inscrição manual no painel.
    enrolled_by uuid REFERENCES users (id) ON DELETE SET NULL,

    started_at   timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT enrollments_active_needs_next_run
        CHECK (status <> 'active' OR next_run_at IS NOT NULL),
    CONSTRAINT enrollments_stopped_needs_reason
        CHECK (status <> 'stopped' OR stop_reason IS NOT NULL)
);

-- ⚑ O índice que o tick de cadência varre, e o único caminho de acesso quente
-- desta tabela:
--     SELECT … FROM enrollments
--      WHERE status = 'active' AND next_run_at <= now()
--      ORDER BY next_run_at
--      FOR UPDATE SKIP LOCKED;
-- Com `status` na frente, o intervalo em next_run_at fica contíguo dentro do
-- prefixo 'active' — o scan lê só o que está vencido, sem tocar nas inscrições
-- paradas ou concluídas, que são a maioria das linhas com o tempo.
CREATE INDEX enrollments_status_next_run_idx ON enrollments (status, next_run_at);

CREATE INDEX enrollments_cadence_idx      ON enrollments (cadence_id, status);
CREATE INDEX enrollments_conversation_idx ON enrollments (conversation_id, status);
CREATE INDEX enrollments_account_idx      ON enrollments (account_id, created_at DESC);

-- Uma conversa não pode estar inscrita duas vezes na mesma cadência ao mesmo
-- tempo — senão a automação que inscreve dispara duas vezes e o lead recebe
-- tudo em dobro. Inscrições encerradas não colidem, então dá para reinscrever.
CREATE UNIQUE INDEX enrollments_one_active_per_cadence
    ON enrollments (cadence_id, conversation_id)
    WHERE status = 'active';

CREATE TRIGGER enrollments_set_updated_at
    BEFORE UPDATE ON enrollments
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down

DROP TABLE IF EXISTS enrollments;
DROP TABLE IF EXISTS cadence_steps;
DROP TABLE IF EXISTS cadences;
