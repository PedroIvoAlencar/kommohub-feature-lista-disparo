-- Instagram Direct como segundo canal.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- instagram_contas: cada conta do Instagram conectada pelo app da Meta do
-- próprio cliente. O token (60 dias, renovável) fica selado como o token das
-- instâncias do WhatsApp; aviso_automatico é a frase com que o robô se
-- identifica, exigência da política da Meta.
--
-- conversations ganha o canal. Até aqui o telefone era a identidade do lead;
-- no Instagram não há telefone, e quem identifica a pessoa é o IGSID, que vale
-- só dentro daquela conta do Instagram — daí o índice único pelo par.
-- anuncio_*: o lead que chegou por anúncio de clique para o Direct.
CREATE TABLE IF NOT EXISTS public.instagram_contas (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    ig_user_id text NOT NULL,
    usuario text DEFAULT ''::text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    token_ref text DEFAULT ''::text NOT NULL,
    token_expira_em timestamp with time zone,
    token_renovado_em timestamp with time zone,
    status text DEFAULT 'conectada'::text NOT NULL,
    ia_ativa boolean DEFAULT true NOT NULL,
    fonte text DEFAULT 'Instagram'::text NOT NULL,
    aviso_automatico text DEFAULT 'Aqui é o assistente virtual da {{empresa}}. Se preferir falar com uma pessoa, é só pedir.'::text NOT NULL,
    conectada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT instagram_contas_pkey PRIMARY KEY (id),
    CONSTRAINT instagram_contas_account_id_ig_user_id_key UNIQUE (account_id, ig_user_id),
    CONSTRAINT instagram_contas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT instagram_contas_status_check CHECK ((status = ANY (ARRAY['conectada'::text, 'expirada'::text, 'desconectada'::text])))
);

ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS canal text DEFAULT 'whatsapp'::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS instagram_conta_id uuid;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS instagram_usuario_id text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS instagram_usuario text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS instagram_foto text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS instagram_perfil_em timestamp with time zone;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS anuncio_id text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS anuncio_titulo text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations DROP CONSTRAINT IF EXISTS conversations_canal_check;
ALTER TABLE public.conversations ADD CONSTRAINT conversations_canal_check
    CHECK ((canal = ANY (ARRAY['whatsapp'::text, 'instagram'::text])));
ALTER TABLE public.conversations DROP CONSTRAINT IF EXISTS conversations_instagram_conta_id_fkey;
ALTER TABLE public.conversations ADD CONSTRAINT conversations_instagram_conta_id_fkey
    FOREIGN KEY (instagram_conta_id) REFERENCES public.instagram_contas(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversations_instagram_usuario ON public.conversations
    USING btree (instagram_conta_id, instagram_usuario_id) WHERE (canal = 'instagram'::text);

ALTER TABLE public.credentials DROP CONSTRAINT IF EXISTS credentials_kind_check;
ALTER TABLE public.credentials ADD CONSTRAINT credentials_kind_check
    CHECK ((kind = ANY (ARRAY['kommo_token'::text, 'uazapi_instance'::text, 'openai_key'::text, 'uazapi_url'::text, 'uazapi_token'::text, 'mcp_produtos_url'::text, 'mcp_produtos_token'::text, 'elevenlabs_key'::text, 'deepseek_key'::text, 'instagram_app_id'::text, 'instagram_app_secret'::text, 'meta_app_secret'::text, 'instagram_verify_token'::text])));

ALTER TABLE public.webhook_events DROP CONSTRAINT IF EXISTS webhook_events_source_check;
ALTER TABLE public.webhook_events ADD CONSTRAINT webhook_events_source_check
    CHECK ((source = ANY (ARRAY['kommo'::text, 'uazapi'::text, 'noreply'::text, 'hook'::text, 'instagram'::text])));
