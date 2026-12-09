-- A ficha local do lead: o valor de cada campo personalizado por conversa.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- É onde a IA e o atendente gravam a ficha — no CRM nativo (conta sem Kommo)
-- e também como espelho local quando há Kommo, para o painel não ir ao CRM a
-- cada tela. Existe na produção desde o CRM nativo (b25947f), mas foi criada
-- sem DDL registrada: é outra diferença que a comparação "instalação nova ×
-- produção" achou quando o migrador nasceu.
--
-- filled_by separa quem preencheu: a reavaliação da IA não sobrescreve o que
-- uma pessoa gravou, e a banca de modelos usa o que a pessoa gravou como
-- gabarito.

CREATE TABLE IF NOT EXISTS public.custom_field_values (
    account_id      uuid NOT NULL REFERENCES public.accounts(id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES public.conversations(id) ON DELETE CASCADE,
    field_id        uuid NOT NULL REFERENCES public.custom_fields(id) ON DELETE CASCADE,
    value           text DEFAULT ''::text NOT NULL,
    filled_by       text DEFAULT 'ai'::text NOT NULL,
    updated_at      timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT custom_field_values_pkey PRIMARY KEY (conversation_id, field_id),
    CONSTRAINT custom_field_values_filled_by_check
        CHECK ((filled_by = ANY (ARRAY['ai'::text, 'human'::text])))
);
CREATE INDEX IF NOT EXISTS idx_cfv_account ON public.custom_field_values (account_id);
