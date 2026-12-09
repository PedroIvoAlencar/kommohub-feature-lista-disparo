-- Plataforma: notificações, preferências, custo de IA, trilha de auditoria e
-- outbox transacional.
--
-- Três destas tabelas não existem no v1 e são ⚑ novas:
--   * `ai_usage`  — lacuna 8: `budget_exceeded` estava nas preferências de
--                   notificação sem nenhum rastreio de custo por trás;
--   * `audit_log` — exigência de LGPD (§9): registrar quem acessou conversas;
--   * `outbox`    — o motor de automações consome eventos de domínio, e sem
--                   outbox o evento e a escrita que o originou não são atômicos.

-- +goose Up

-- ---------------------------------------------------------------- notifications

CREATE TABLE notifications (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    level    notification_level    NOT NULL DEFAULT 'info',
    category notification_category NOT NULL DEFAULT 'system',
    -- Preenchido quando a notificação nasce de um dos 6 eventos da matriz de
    -- preferências; NULL quando é avulsa (ação `notificar_admin`).
    event    notification_event,

    title text NOT NULL CHECK (length(btrim(title)) > 0),
    body  text,
    -- Rota do SPA para onde o clique leva: "/conversas/<uuid>".
    link  text,
    meta  jsonb NOT NULL DEFAULT '{}',

    read_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT notifications_meta_is_object CHECK (jsonb_typeof(meta) = 'object')
);

-- A central de notificações e o badge da sidebar. `read_at` no meio permite ao
-- planner separar lidas de não lidas antes de ordenar pelo tempo.
-- ⚑ Lacuna 4: no v1 o badge era `OQ ? 0 : unread` — ou seja, sempre zero em
-- produção. A contagem passa a sair daqui.
CREATE INDEX notifications_account_read_created_idx
    ON notifications (account_id, read_at, created_at DESC);

-- O caminho quente é "quantas não lidas?": índice parcial, pequeno e sempre
-- em cache.
CREATE INDEX notifications_unread_idx
    ON notifications (account_id, created_at DESC)
    WHERE read_at IS NULL;

-- Filtro por categoria (§2.10).
CREATE INDEX notifications_account_category_idx
    ON notifications (account_id, category, created_at DESC);

-- ---------------------------------------------------------------- notification_prefs

-- A matriz evento × canal (§2.10): 6 eventos × 3 canais por conta.
-- A ausência de linha significa "usar o padrão do código", e não "desligado" —
-- assim adicionar um evento novo não exige backfill.
CREATE TABLE notification_prefs (
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    event      notification_event   NOT NULL,
    channel    notification_channel NOT NULL,
    enabled    boolean NOT NULL DEFAULT true,
    updated_at timestamptz NOT NULL DEFAULT now(),

    PRIMARY KEY (account_id, event, channel)
);

COMMENT ON TABLE notification_prefs IS
    'Alertas críticos (level=critical) são forçados no canal `panel` independentemente da preferência.';

CREATE TRIGGER notification_prefs_set_updated_at
    BEFORE UPDATE ON notification_prefs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- ai_usage

-- ⚑ Lacuna 8. Agregado diário por (conta, dia, modelo). Não é log de chamada:
-- o log de tokens por turno já está em `messages`. Aqui é o rollup que o
-- dashboard lê e contra o qual `account_settings.monthly_budget_cents` é
-- comparado — um UPSERT por chamada de LLM, incrementando os contadores.
--
-- Custo em centavos inteiros (não float): dinheiro nunca em ponto flutuante.
-- Guardamos o custo já calculado porque a tabela de preços da OpenAI muda, e o
-- histórico precisa refletir o que foi cobrado na época, não o preço de hoje.
CREATE TABLE ai_usage (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    day   date NOT NULL,
    model text NOT NULL,

    tokens_in  bigint NOT NULL DEFAULT 0 CHECK (tokens_in  >= 0),
    tokens_out bigint NOT NULL DEFAULT 0 CHECK (tokens_out >= 0),
    cost_cents bigint NOT NULL DEFAULT 0 CHECK (cost_cents >= 0),
    requests   bigint NOT NULL DEFAULT 0 CHECK (requests   >= 0),

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Alvo do ON CONFLICT do UPSERT.
CREATE UNIQUE INDEX ai_usage_account_day_model_key ON ai_usage (account_id, day, model);
-- "Quanto esta conta gastou no mês corrente?" — a pergunta do guard de orçamento.
CREATE INDEX ai_usage_account_day_idx ON ai_usage (account_id, day DESC);

COMMENT ON COLUMN ai_usage.cost_cents IS
    'Centavos de USD, inteiro. Calculado na escrita com a tabela de preços vigente.';

CREATE TRIGGER ai_usage_set_updated_at
    BEFORE UPDATE ON ai_usage
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- audit_log

-- ⚑ Trilha de auditoria. Append-only por convenção (e por GRANT: o role da
-- aplicação recebe INSERT e SELECT, nunca UPDATE ou DELETE — ver 00011).
--
-- `account_id` é NULLABLE de propósito: eventos de plataforma (login, criação de
-- usuário, troca de plano) não pertencem a nenhuma conta. A policy de RLS
-- compara com `app_current_account()`, então linhas com NULL simplesmente não
-- aparecem para nenhum tenant — que é o comportamento correto.
CREATE TABLE audit_log (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid REFERENCES accounts (id) ON DELETE SET NULL,
    actor_id   uuid REFERENCES users (id)    ON DELETE SET NULL,

    -- "account.deleted", "settings.kommo_token.rotated", "conversation.read"
    action      text NOT NULL CHECK (length(btrim(action)) > 0),
    target_type text,
    target_id   uuid,

    before jsonb,
    after  jsonb,

    ip         inet,
    user_agent text,
    -- Correlaciona a linha com o trace OTel do request que a produziu.
    trace_id   text,

    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX audit_log_account_idx ON audit_log (account_id, created_at DESC);
CREATE INDEX audit_log_actor_idx   ON audit_log (actor_id, created_at DESC);
CREATE INDEX audit_log_target_idx  ON audit_log (target_type, target_id, created_at DESC);
CREATE INDEX audit_log_action_idx  ON audit_log (action, created_at DESC);

COMMENT ON TABLE audit_log IS
    'Append-only. account_id NULL = evento de plataforma, invisível aos tenants por RLS.';

-- ---------------------------------------------------------------- outbox

-- ⚑ Outbox transacional. A escrita de domínio e a publicação do evento entram na
-- MESMA transação; um relay no worker lê as linhas não publicadas, empurra para
-- o asynq/Redis e marca `published_at`. Sem isso, "gravou a mensagem mas o
-- evento se perdeu" (ou o inverso) é questão de tempo — e é o bug que faz uma
-- automação não disparar sem deixar rastro.
CREATE TABLE outbox (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    -- "conversation", "lead", "message", "enrollment"
    aggregate    text NOT NULL CHECK (length(btrim(aggregate)) > 0),
    aggregate_id uuid,
    -- "message.received", "message.sent", "lead.created", "stage.changed",
    -- "no_reply.detected"
    event_type   text NOT NULL CHECK (length(btrim(event_type)) > 0),
    payload      jsonb NOT NULL DEFAULT '{}',

    published_at timestamptz,
    attempts     integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error   text,

    created_at   timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT outbox_payload_is_object CHECK (jsonb_typeof(payload) = 'object')
);

-- A varredura do relay. Índice parcial: a tabela cresce sem limite, mas a parte
-- pendente é sempre pequena — o índice fica minúsculo e o scan é O(pendentes),
-- não O(histórico).
CREATE INDEX outbox_pending_idx
    ON outbox (created_at)
    WHERE published_at IS NULL;

CREATE INDEX outbox_account_idx ON outbox (account_id, created_at DESC);
CREATE INDEX outbox_aggregate_idx ON outbox (aggregate, aggregate_id, created_at DESC);

-- +goose Down

DROP TABLE IF EXISTS outbox;
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS ai_usage;
DROP TABLE IF EXISTS notification_prefs;
DROP TABLE IF EXISTS notifications;
