-- Conversas que chegam por um serviço de integração. O Mercado Livre é o
-- primeiro canal.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Como no Instagram, quem identifica o cliente não é um telefone: é o id dele
-- na plataforma, que só vale dentro da conta conectada (integracao_contas) —
-- daí o índice único pelo par. integracao_usuario é o apelido público.
--
-- Uma conversa de integração tem fios (threads): cada pergunta de um anúncio,
-- o chat de cada venda. A mensagem guarda o fio dela (thread_externo, "tipo:id")
-- e o que ela cita (contexto: o anúncio perguntado). O estado de cada fio
-- mora em integracao_threads: a pergunta ainda espera resposta, foi
-- respondida, ou saiu do ar — é por ele que a resposta sabe para onde ir. O
-- fio que aceita várias respostas (o chat da venda) espera resposta quando o
-- cliente falou depois da nossa última mensagem (ultima_entrada_em contra
-- ultima_saida_em).
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS integracao_conta_id uuid;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS integracao_usuario_id text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS integracao_usuario text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations DROP CONSTRAINT IF EXISTS conversations_canal_check;
ALTER TABLE public.conversations ADD CONSTRAINT conversations_canal_check
    CHECK ((canal = ANY (ARRAY['whatsapp'::text, 'instagram'::text, 'mercadolivre'::text])));
ALTER TABLE public.conversations DROP CONSTRAINT IF EXISTS conversations_integracao_conta_id_fkey;
ALTER TABLE public.conversations ADD CONSTRAINT conversations_integracao_conta_id_fkey
    FOREIGN KEY (integracao_conta_id) REFERENCES public.integracao_contas(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversations_integracao_usuario ON public.conversations
    USING btree (integracao_conta_id, integracao_usuario_id) WHERE (integracao_conta_id IS NOT NULL);

ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS thread_externo text DEFAULT ''::text NOT NULL;
ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS contexto jsonb DEFAULT '{}'::jsonb NOT NULL;

CREATE TABLE IF NOT EXISTS public.integracao_threads (
    conversation_id uuid NOT NULL,
    account_id uuid NOT NULL,
    tipo text NOT NULL,
    externo text NOT NULL,
    status text DEFAULT 'aberta'::text NOT NULL,
    motivo text DEFAULT ''::text NOT NULL,
    contexto jsonb DEFAULT '{}'::jsonb NOT NULL,
    ultima_entrada_em timestamp with time zone,
    ultima_saida_em timestamp with time zone,
    respondida_em timestamp with time zone,
    criada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT integracao_threads_pkey PRIMARY KEY (conversation_id, tipo, externo),
    CONSTRAINT integracao_threads_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE,
    CONSTRAINT integracao_threads_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT integracao_threads_status_check CHECK ((status = ANY (ARRAY['aberta'::text, 'respondida'::text, 'encerrada'::text, 'bloqueada'::text])))
);
CREATE INDEX IF NOT EXISTS idx_integracao_threads_abertas ON public.integracao_threads
    USING btree (conversation_id, criada_em) WHERE (status = 'aberta'::text);
