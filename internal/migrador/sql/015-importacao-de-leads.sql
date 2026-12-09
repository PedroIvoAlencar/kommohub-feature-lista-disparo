-- Importação de leads por planilha.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Três tabelas só da v2 — o v1 não as conhece e não as lê:
--   lead_imports      o trabalho: o arquivo, como foi lido, o mapeamento
--                     confirmado e os contadores. Uma execução por conta por
--                     vez (índice único parcial).
--   lead_import_rows  uma linha por linha do arquivo, com o status dela. É o
--                     que torna a execução retomável linha a linha (só as
--                     'pending' andam), dá o relatório de graça e deixa o
--                     expurgo LGPD num UPDATE.
--   imported_leads    de onde o lead veio e se ele já escreveu. Enquanto
--                     first_contact_at é NULL, nenhuma automação por tempo o
--                     alcança — a importação não fala com ninguém.
--
-- E o filled_by de custom_field_values passa a aceitar 'import': valor de
-- planilha não é valor que a equipe confirmou na conversa, e a banca de
-- modelos usa 'human' como gabarito. custom_field_values é da v2 (nasceu com
-- o CRM nativo), então alterar o CHECK não afeta o v1.

CREATE TABLE IF NOT EXISTS public.lead_imports (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    created_by uuid,
    file_name text DEFAULT ''::text NOT NULL,
    file_sha256 text DEFAULT ''::text NOT NULL,
    file_content bytea DEFAULT '\x'::bytea NOT NULL,
    encoding text DEFAULT 'utf-8'::text NOT NULL,
    delimiter text DEFAULT ','::text NOT NULL,
    header_row integer DEFAULT 1 NOT NULL,
    columns jsonb DEFAULT '[]'::jsonb NOT NULL,
    warnings jsonb DEFAULT '[]'::jsonb NOT NULL,
    mapping jsonb DEFAULT '[]'::jsonb NOT NULL,
    options jsonb DEFAULT '{}'::jsonb NOT NULL,
    plan_hash text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'draft'::text NOT NULL,
    total_rows integer DEFAULT 0 NOT NULL,
    processed integer DEFAULT 0 NOT NULL,
    created integer DEFAULT 0 NOT NULL,
    updated integer DEFAULT 0 NOT NULL,
    skipped integer DEFAULT 0 NOT NULL,
    failed integer DEFAULT 0 NOT NULL,
    lease_until timestamp with time zone,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT lead_imports_pkey PRIMARY KEY (id),
    CONSTRAINT lead_imports_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT lead_imports_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL,
    CONSTRAINT lead_imports_status_check CHECK ((status = ANY (ARRAY['draft'::text, 'validated'::text, 'running'::text, 'done'::text, 'cancelled'::text, 'failed'::text, 'expired'::text])))
);

CREATE INDEX IF NOT EXISTS idx_lead_imports_account ON public.lead_imports USING btree (account_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS lead_imports_uma_em_execucao ON public.lead_imports USING btree (account_id) WHERE (status = 'running'::text);

CREATE TABLE IF NOT EXISTS public.lead_import_rows (
    import_id uuid NOT NULL,
    line_no integer NOT NULL,
    account_id uuid NOT NULL,
    cells jsonb DEFAULT '[]'::jsonb NOT NULL,
    phone text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    conversation_id uuid,
    problems jsonb DEFAULT '[]'::jsonb NOT NULL,
    applied jsonb DEFAULT '{}'::jsonb NOT NULL,
    processed_at timestamp with time zone,
    CONSTRAINT lead_import_rows_pkey PRIMARY KEY (import_id, line_no),
    CONSTRAINT lead_import_rows_import_id_fkey FOREIGN KEY (import_id) REFERENCES public.lead_imports(id) ON DELETE CASCADE,
    CONSTRAINT lead_import_rows_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT lead_import_rows_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE SET NULL,
    CONSTRAINT lead_import_rows_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'created'::text, 'updated'::text, 'skipped'::text, 'error'::text])))
);

CREATE INDEX IF NOT EXISTS idx_lead_import_rows_status ON public.lead_import_rows USING btree (import_id, status, line_no);
CREATE INDEX IF NOT EXISTS idx_lead_import_rows_conversation ON public.lead_import_rows USING btree (conversation_id);

CREATE TABLE IF NOT EXISTS public.imported_leads (
    conversation_id uuid NOT NULL,
    account_id uuid NOT NULL,
    import_id uuid,
    line_no integer,
    first_contact_at timestamp with time zone,
    card_status text DEFAULT 'pending'::text NOT NULL,
    card_attempts integer DEFAULT 0 NOT NULL,
    card_error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT imported_leads_pkey PRIMARY KEY (conversation_id),
    CONSTRAINT imported_leads_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE,
    CONSTRAINT imported_leads_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT imported_leads_import_id_fkey FOREIGN KEY (import_id) REFERENCES public.lead_imports(id) ON DELETE SET NULL,
    CONSTRAINT imported_leads_card_status_check CHECK ((card_status = ANY (ARRAY['pending'::text, 'done'::text, 'no_kommo'::text, 'failed'::text])))
);

CREATE INDEX IF NOT EXISTS idx_imported_leads_aguardando ON public.imported_leads USING btree (account_id) WHERE (first_contact_at IS NULL);

ALTER TABLE public.custom_field_values DROP CONSTRAINT IF EXISTS custom_field_values_filled_by_check;
ALTER TABLE public.custom_field_values ADD CONSTRAINT custom_field_values_filled_by_check
    CHECK ((filled_by = ANY (ARRAY['ai'::text, 'human'::text, 'import'::text])));
