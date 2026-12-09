-- Conversas e mensagens.
--
-- `messages` é ⚑ particionada por RANGE em `created_at`, uma partição por mês.
-- Três motivos, em ordem de importância:
--
--   1. **Expurgo LGPD vira DROP PARTITION.** A retenção configurável (90/180/365
--      dias, §2.11) no v1 seria um DELETE varrendo milhões de linhas, gerando
--      bloat, WAL e vacuum. `DROP TABLE messages_2026_02` é instantâneo, não
--      gera WAL de linha e devolve o espaço ao sistema de arquivos na hora.
--   2. O inbox só lê os últimos dias: o planner faz partition pruning e nem
--      abre as partições antigas.
--   3. VACUUM, REINDEX e backup passam a ser por mês, não pela tabela inteira.
--
-- **Atenção à PK:** em tabela particionada, todo índice único — inclusive a
-- chave primária — precisa conter as colunas da chave de partição. Por isso a PK
-- é `(id, created_at)` e não `(id)`. O `id` sozinho continua sendo único na
-- prática, porque é UUID v7 gerado pela aplicação; o `created_at` entra só para
-- satisfazer o Postgres. Quem referencia uma mensagem carrega o par.

-- +goose Up

-- ---------------------------------------------------------------- conversations

CREATE TABLE conversations (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id        uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    -- Card no Kommo. NULL em conta `solo` (sem CRM) ou antes de o lead existir.
    external_lead_id    bigint,
    external_contact_id bigint,

    phone             text NOT NULL,          -- E.164, sem máscara
    name              text,

    pipeline_id       uuid REFERENCES pipelines (id) ON DELETE SET NULL,
    stage_id          uuid REFERENCES stages (id)    ON DELETE SET NULL,

    status            conversation_status NOT NULL DEFAULT 'ai_active',
    -- `paused` é a chave manual "pausar IA" e é ortogonal a `status`: dá para
    -- estar pausada e mesmo assim em handoff.
    paused            boolean NOT NULL DEFAULT false,
    human_owner_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    handoff_at        timestamptz,

    -- Registro de consentimento de opt-out (§9, LGPD). Guardamos quando e com
    -- que texto o lead pediu para parar.
    opted_out_at      timestamptz,
    opt_out_reason    text,

    last_message_at   timestamptz,
    last_inbound_at   timestamptz,
    last_outbound_at  timestamptz,
    unread_count      integer NOT NULL DEFAULT 0 CHECK (unread_count >= 0),

    -- Época do debounce (§4.2). Cada mensagem nova incrementa; o job agendado
    -- compara a época que capturou com a atual e vira no-op se chegou mensagem
    -- mais nova. Fica no Postgres além do Redis para sobreviver a um flush.
    turn_epoch        bigint NOT NULL DEFAULT 0,

    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT conversations_human_needs_owner
        CHECK (status <> 'human' OR human_owner_id IS NOT NULL)
);

-- Uma conversa por telefone dentro da conta: é assim que o webhook de entrada
-- resolve a conversa a partir do número.
CREATE UNIQUE INDEX conversations_account_phone_key
    ON conversations (account_id, phone);

-- E uma por card do Kommo, para o webhook de eventos do CRM resolver o outro lado.
CREATE UNIQUE INDEX conversations_account_lead_key
    ON conversations (account_id, external_lead_id)
    WHERE external_lead_id IS NOT NULL;

-- O índice do inbox: lista da conta ordenada pela última mensagem.
-- NULLS LAST porque conversa sem mensagem nenhuma vai para o fim.
CREATE INDEX conversations_account_last_message_idx
    ON conversations (account_id, last_message_at DESC NULLS LAST);

-- Filtro por status (§2.6) e por etapa.
CREATE INDEX conversations_account_status_idx ON conversations (account_id, status);
CREATE INDEX conversations_account_stage_idx  ON conversations (account_id, stage_id)
    WHERE stage_id IS NOT NULL;

-- ⚑ Lacuna 17: no v1 a busca por nome/telefone era feita no cliente sobre a
-- lista inteira. Aqui vai para o servidor. GIN + pg_trgm resolve o `ILIKE
-- '%fragmento%'`, que nenhum B-tree resolve; `btree_gin` permite prefixar por
-- account_id, o que mantém o índice útil num banco multi-tenant.
CREATE INDEX conversations_search_idx
    ON conversations USING gin (account_id, name gin_trgm_ops, phone gin_trgm_ops);

-- Varredura do gatilho `sem_resposta`.
CREATE INDEX conversations_no_reply_idx
    ON conversations (account_id, last_inbound_at)
    WHERE status <> 'closed';

COMMENT ON COLUMN conversations.turn_epoch IS
    'Contador de debounce: incrementa a cada mensagem recebida; o job de turno descarta se a época mudou.';

CREATE TRIGGER conversations_set_updated_at
    BEFORE UPDATE ON conversations
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- messages

CREATE TABLE messages (
    id              uuid NOT NULL DEFAULT gen_random_uuid(),
    -- Denormalizado de conversations para viabilizar o RLS por linha e evitar
    -- um JOIN em toda policy.
    account_id      uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,

    -- id da mensagem no provedor de WhatsApp. Base da idempotência do webhook.
    external_id     text,

    author          message_author NOT NULL,
    type            message_type   NOT NULL DEFAULT 'text',

    body            text,
    -- Transcrição da IA para áudio (§2.6). Preenchida por job assíncrono.
    transcription   text,

    -- Chave no S3, não URL: a URL é assinada na leitura, com TTL curto.
    media_key       text,
    media_mime      text,
    -- ⚑ Lacuna 9: no v1 a duração do áudio era hardcoded em "0:19".
    duration_seconds integer CHECK (duration_seconds IS NULL OR duration_seconds >= 0),

    tokens_in       integer CHECK (tokens_in  IS NULL OR tokens_in  >= 0),
    tokens_out      integer CHECK (tokens_out IS NULL OR tokens_out >= 0),

    -- Falha de envio (provedor fora, número inválido) fica na própria mensagem.
    error           text,
    delivered_at    timestamptz,
    read_at         timestamptz,

    created_at      timestamptz NOT NULL DEFAULT now(),

    -- A chave de partição PRECISA estar na PK. Ver o cabeçalho do arquivo.
    PRIMARY KEY (id, created_at),

    CONSTRAINT messages_media_needs_key
        CHECK (type NOT IN ('image', 'audio', 'video', 'document', 'sticker')
               OR media_key IS NOT NULL)
) PARTITION BY RANGE (created_at);

COMMENT ON TABLE messages IS
    'Particionada por mês em created_at. O expurgo de retenção LGPD é DROP PARTITION, não DELETE.';

-- O índice da thread: as mensagens de uma conversa, mais recentes primeiro.
-- Em tabela particionada isto cria um índice em cada partição, e o planner faz
-- pruning antes de tocá-los.
CREATE INDEX messages_conversation_created_idx
    ON messages (conversation_id, created_at DESC);

CREATE INDEX messages_account_created_idx
    ON messages (account_id, created_at DESC);

-- Backstop de idempotência do webhook. A trava de verdade é o SETNX no Redis
-- (§4.2, TTL 24 h); este índice cobre o caso do Redis ter sido esvaziado.
-- Uniqueness em tabela particionada é garantida **por partição** — o que basta,
-- porque a duplicata de webhook chega em segundos, dentro do mesmo mês.
-- Não é parcial: `external_id` NULL (mensagens originadas no painel) nunca
-- colide, pois NULL não é igual a NULL em índice único.
CREATE UNIQUE INDEX messages_account_external_key
    ON messages (account_id, external_id, created_at);

-- ---------------------------------------------------------------- partições

-- Cria (se não existir) a partição mensal que contém `p_month`.
-- Devolve o nome da partição. Chamada pela migration abaixo, pelo job mensal do
-- worker (`partitions.ensure`) e pelos testes.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION create_messages_partition(p_month date)
RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    v_start date := date_trunc('month', p_month)::date;
    v_end   date := (date_trunc('month', p_month) + interval '1 month')::date;
    v_name  text := format('messages_%s', to_char(v_start, 'YYYY_MM'));
BEGIN
    IF to_regclass(format('public.%I', v_name)) IS NOT NULL THEN
        RETURN v_name;
    END IF;

    EXECUTE format(
        'CREATE TABLE %I PARTITION OF messages FOR VALUES FROM (%L) TO (%L)',
        v_name, v_start, v_end
    );

    -- Uma partição nova precisa nascer com RLS ligado, senão vira um furo no
    -- isolamento para quem consultar a partição diretamente. O role só existe a
    -- partir de 00011 — por isso o guarda.
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', v_name);

    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_app') THEN
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO kommohub_app', v_name);
        EXECUTE format($p$
            CREATE POLICY tenant_isolation ON %I
                FOR ALL TO kommohub_app
                USING (account_id = app_current_account())
                WITH CHECK (account_id = app_current_account())
        $p$, v_name);
    END IF;

    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_migrator') THEN
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO kommohub_migrator', v_name);
        EXECUTE format($p$
            CREATE POLICY platform_escape ON %I
                FOR ALL TO kommohub_migrator
                USING (true) WITH CHECK (true)
        $p$, v_name);
    END IF;

    RETURN v_name;
END;
$$;
-- +goose StatementEnd

-- Garante as partições dos próximos `p_months` meses a partir de hoje.
-- O worker roda isto todo dia 1 (tarefa periódica do asynq). Se algum dia
-- falhar, a partição DEFAULT segura as mensagens sem perder nada.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION ensure_messages_partitions(p_months integer DEFAULT 6)
RETURNS SETOF text
LANGUAGE plpgsql AS $$
DECLARE
    i integer;
BEGIN
    FOR i IN 0 .. GREATEST(p_months - 1, 0) LOOP
        RETURN NEXT create_messages_partition((current_date + (i || ' month')::interval)::date);
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- Expurgo LGPD. Derruba toda partição cujo intervalo termina antes do corte.
-- É o que a retenção configurável de `account_settings.retention_days` executa.
--
-- Ressalva honesta: a partição é global, não por conta. Só dá para derrubar a
-- partição quando o corte vale para TODAS as contas — na prática, o corte é o
-- `max(retention_days)` entre as contas ativas. O expurgo mais agressivo de uma
-- conta específica continua sendo DELETE, mas restrito a um mês e a um
-- account_id, o que é uma fração do custo do DELETE global do v1.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION drop_messages_partitions_before(p_cutoff date)
RETURNS SETOF text
LANGUAGE plpgsql AS $$
DECLARE
    r record;
BEGIN
    FOR r IN
        SELECT c.relname,
               pg_get_expr(c.relpartbound, c.oid) AS bound
        FROM pg_class c
        JOIN pg_inherits i ON i.inhrelid = c.oid
        WHERE i.inhparent = 'public.messages'::regclass
          AND c.relname <> 'messages_default'
        ORDER BY c.relname
    LOOP
        -- O bound tem a forma: FOR VALUES FROM ('2026-01-01...') TO ('2026-02-01...')
        IF (regexp_match(r.bound, 'TO \(''([0-9-]{10})'))[1]::date <= date_trunc('month', p_cutoff)::date THEN
            EXECUTE format('DROP TABLE %I', r.relname);
            RETURN NEXT r.relname;
        END IF;
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- Partição de escape. Nada deveria cair aqui; se cair, é sinal de que o job
-- mensal falhou. Alerta em cima de `count(*) > 0` nela.
--
-- Custo conhecido: com uma DEFAULT presente, criar uma partição nova exige lock
-- e varredura da DEFAULT para provar que nenhuma linha pertence ao intervalo
-- novo. Como ela vive vazia, a varredura é instantânea.
CREATE TABLE messages_default PARTITION OF messages DEFAULT;

-- Cria as partições dos próximos 6 meses. É deliberadamente relativo a
-- `current_date` e não uma lista fixa: a migration precisa produzir partições
-- úteis tanto hoje quanto num banco criado do zero daqui a um ano.
SELECT ensure_messages_partitions(6);

-- +goose Down

DROP FUNCTION IF EXISTS drop_messages_partitions_before(date);
DROP FUNCTION IF EXISTS ensure_messages_partitions(integer);
DROP FUNCTION IF EXISTS create_messages_partition(date);
-- DROP na tabela particionada leva junto todas as partições.
DROP TABLE IF EXISTS messages;
DROP TABLE IF EXISTS conversations;
