-- As tabelas e colunas que a v2 acrescentou ao banco do v1 na primeira leva.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Era o `varredura -ddl`. Tudo aqui é ADITIVO: tabela nova que a v1 nunca
-- enxerga, ou coluna nova com default — nada é removido nem alterado, e a
-- unicidade de whatsapp_instances não é tocada. Algumas tabelas também nascem
-- nas migrations 001 a 003, com a mesma definição; o IF NOT EXISTS deixa a
-- primeira que rodar valer.

CREATE TABLE IF NOT EXISTS public.agent_turn_claims (
    conversation_id    uuid NOT NULL,
    inbound_message_id uuid NOT NULL,
    claimed_at         timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (conversation_id, inbound_message_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_turn_claims_quando
    ON public.agent_turn_claims (claimed_at);

-- Áudio: a chave do objeto no bucket (a URL é assinada na leitura, com validade
-- curta — URL não se guarda, ela expira), o tipo real do arquivo e a duração
-- medida. A duração fecha a lacuna 9: a v1 exibia "0:19" fixo em todo áudio.
ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS media_key text NOT NULL DEFAULT '';
ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS media_mime text NOT NULL DEFAULT '';
ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS duration_seconds integer NOT NULL DEFAULT 0;

-- Responsável pela conversa e o rodízio que o distribui.
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS assignee_user_id uuid;
CREATE INDEX IF NOT EXISTS idx_conversations_assignee
    ON public.conversations (account_id, assignee_user_id);

CREATE TABLE IF NOT EXISTS public.assignment_config (
    account_id            uuid PRIMARY KEY REFERENCES public.accounts(id) ON DELETE CASCADE,
    enabled               boolean NOT NULL DEFAULT false,
    on_create             boolean NOT NULL DEFAULT true,
    on_handoff            boolean NOT NULL DEFAULT true,
    last_assignee_user_id uuid,
    updated_at            timestamp with time zone DEFAULT now() NOT NULL
);

-- O rastro das automações disparadas: é o que sustenta o cooldown e o
-- "uma vez por conversa".
CREATE TABLE IF NOT EXISTS public.automation_dispatches (
    account_id      uuid NOT NULL,
    conversation_id uuid NOT NULL,
    rule_id         uuid,
    kind            text NOT NULL DEFAULT 'regra',
    message_sent    boolean NOT NULL DEFAULT false,
    created_at      timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_automation_dispatches_conv
    ON public.automation_dispatches (conversation_id, created_at);
CREATE INDEX IF NOT EXISTS idx_automation_dispatches_regra
    ON public.automation_dispatches (rule_id, conversation_id, created_at);

CREATE TABLE IF NOT EXISTS public.conversation_instances (
    conversation_id uuid PRIMARY KEY
        REFERENCES public.conversations(id) ON DELETE CASCADE,
    instance_id     uuid NOT NULL
        REFERENCES public.whatsapp_instances(id) ON DELETE CASCADE,
    created_at      timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_conversation_instances_instance
    ON public.conversation_instances (instance_id);

-- O catálogo de produtos do painel (foto, vídeo ou arquivo que a IA envia).
CREATE TABLE IF NOT EXISTS public.products (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id   uuid NOT NULL REFERENCES public.accounts(id) ON DELETE CASCADE,
    name         text NOT NULL,
    description  text NOT NULL DEFAULT '',
    media_type   text NOT NULL DEFAULT 'image',
    media_url    text NOT NULL DEFAULT '',
    media_key    text NOT NULL DEFAULT '',
    media_name   text NOT NULL DEFAULT '',
    caption      text NOT NULL DEFAULT '',
    file_name    text NOT NULL DEFAULT '',
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamp with time zone NOT NULL DEFAULT now(),
    updated_at   timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT products_media_type_check
        CHECK (media_type = ANY (ARRAY['image'::text, 'video'::text, 'document'::text]))
);
CREATE INDEX IF NOT EXISTS products_account_idx ON public.products (account_id, active, name);

CREATE TABLE IF NOT EXISTS public.whatsapp_instance_settings (
    instance_id  uuid PRIMARY KEY
        REFERENCES public.whatsapp_instances(id) ON DELETE CASCADE,
    ai_enabled   boolean DEFAULT true NOT NULL,
    source_label text DEFAULT ''::text NOT NULL,
    updated_at   timestamp with time zone DEFAULT now() NOT NULL
);
