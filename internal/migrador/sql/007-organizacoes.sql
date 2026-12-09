-- Organizações: o dono das contas no cadastro self-service.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Era o `varredura -ddl-org`. Altera users e accounts, que a v1 divide — mas só
-- com coluna nova e anulável, que a v1 não lê: quem mapeia colunas por nome não
-- percebe a diferença.

CREATE TABLE IF NOT EXISTS public.orgs (
    id            uuid DEFAULT gen_random_uuid() NOT NULL PRIMARY KEY,
    name          text NOT NULL,
    plan          text DEFAULT 'trial'::text NOT NULL,
    trial_ends_at timestamp with time zone,
    created_at    timestamp with time zone DEFAULT now() NOT NULL,
    updated_at    timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE public.users    ADD COLUMN IF NOT EXISTS org_id uuid;
ALTER TABLE public.accounts ADD COLUMN IF NOT EXISTS org_id uuid;

CREATE INDEX IF NOT EXISTS idx_users_org    ON public.users    (org_id);
CREATE INDEX IF NOT EXISTS idx_accounts_org ON public.accounts (org_id);
