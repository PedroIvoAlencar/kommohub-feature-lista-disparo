-- A Máquina de Vendas: o mapa das etapas nos papéis do funil, o valor do
-- negócio na conversa e o índice do painel.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Como o Hermes, a Máquina não tem serviço próprio: ligar é a linha em
-- integracoes_ativas.
ALTER TABLE public.integracoes_ativas DROP CONSTRAINT IF EXISTS integracoes_ativas_integracao_check;
ALTER TABLE public.integracoes_ativas ADD CONSTRAINT integracoes_ativas_integracao_check
    CHECK ((integracao = ANY (ARRAY['mercadolivre'::text, 'olx'::text, 'hermes'::text, 'maquinadevendas'::text])));

-- O papel de cada etapa na Máquina. Cada conta tem o próprio funil, com nomes
-- e quantidade de etapas próprios; o papel é o que torna "chegou a Proposta"
-- uma pergunta que vale para todas. Etapa sem linha aqui está "sem papel".
-- sugerido fica true enquanto ninguém confirmou o palpite feito ao ligar.
CREATE TABLE IF NOT EXISTS public.maquina_etapas (
    account_id uuid NOT NULL,
    stage_id uuid NOT NULL,
    papel text NOT NULL,
    sugerido boolean DEFAULT false NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT maquina_etapas_pkey PRIMARY KEY (account_id, stage_id),
    CONSTRAINT maquina_etapas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT maquina_etapas_stage_id_fkey FOREIGN KEY (stage_id) REFERENCES public.pipeline_stages(id) ON DELETE CASCADE,
    CONSTRAINT maquina_etapas_papel_check CHECK ((papel = ANY (ARRAY['novo'::text, 'em_conversa'::text, 'qualificado'::text, 'proposta'::text, 'ganho'::text, 'perdido'::text, 'ignorar'::text])))
);

-- O valor do negócio, em centavos, como o Kommo o tem no card (o price). NULL
-- é "nunca veio": conta do CRM nativo, ou card que ainda não passou por um
-- evento depois desta migration.
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS valor_centavos bigint;

-- O funil do painel recorta as conversas pela data de criação.
CREATE INDEX IF NOT EXISTS idx_conversations_conta_criacao ON public.conversations
    USING btree (account_id, created_at);
