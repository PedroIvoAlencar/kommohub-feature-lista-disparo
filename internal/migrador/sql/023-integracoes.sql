-- Integrações: cada plataforma (Mercado Livre, …) roda num serviço próprio, e
-- cada conta liga a que quiser, quando quiser.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- O serviço guarda no schema DELE os tokens, a caixa de entrada e os caches.
-- Aqui fica o lado do núcleo:
--
-- integracoes_ativas: quem ligou o quê nesta conta. Desligar apaga a linha.
--
-- integracao_contas: o espelho das contas conectadas na plataforma (o
-- vendedor do Mercado Livre), com o que decide o atendimento — os
-- interruptores da IA, o lead por pedido e o catálogo — e o estado que o
-- painel mostra. Desconectar não apaga a linha: reconectar o mesmo vendedor
-- religa as conversas antigas, como no Instagram. A etapa do pedido é
-- guardada pelo id (nunca pelo nome, que muda — lacuna 11).
--
-- Os interruptores nascem DESLIGADOS: no Mercado Livre a resposta a uma
-- pergunta é pública e não se apaga, então a IA só fala quando alguém ligou.
CREATE TABLE IF NOT EXISTS public.integracoes_ativas (
    account_id uuid NOT NULL,
    integracao text NOT NULL,
    ativada_em timestamp with time zone DEFAULT now() NOT NULL,
    ativada_por uuid,
    CONSTRAINT integracoes_ativas_pkey PRIMARY KEY (account_id, integracao),
    CONSTRAINT integracoes_ativas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT integracoes_ativas_ativada_por_fkey FOREIGN KEY (ativada_por) REFERENCES public.users(id) ON DELETE SET NULL,
    CONSTRAINT integracoes_ativas_integracao_check CHECK ((integracao = ANY (ARRAY['mercadolivre'::text])))
);

CREATE TABLE IF NOT EXISTS public.integracao_contas (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    integracao text NOT NULL,
    externo_id text NOT NULL,
    usuario text DEFAULT ''::text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'conectada'::text NOT NULL,
    motivo_status text DEFAULT ''::text NOT NULL,
    ia_ativa boolean DEFAULT false NOT NULL,
    ia_em_publico boolean DEFAULT false NOT NULL,
    fonte text DEFAULT ''::text NOT NULL,
    lead_por_pedido boolean DEFAULT false NOT NULL,
    etapa_do_pedido uuid,
    catalogo boolean DEFAULT false NOT NULL,
    conectada_em timestamp with time zone DEFAULT now() NOT NULL,
    atualizada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT integracao_contas_pkey PRIMARY KEY (id),
    CONSTRAINT integracao_contas_account_id_integracao_externo_id_key UNIQUE (account_id, integracao, externo_id),
    CONSTRAINT integracao_contas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT integracao_contas_etapa_do_pedido_fkey FOREIGN KEY (etapa_do_pedido) REFERENCES public.pipeline_stages(id) ON DELETE SET NULL,
    CONSTRAINT integracao_contas_integracao_check CHECK ((integracao = ANY (ARRAY['mercadolivre'::text]))),
    CONSTRAINT integracao_contas_status_check CHECK ((status = ANY (ARRAY['conectada'::text, 'expirada'::text, 'desconectada'::text])))
);

-- Os eventos que os serviços entregam passam pelo mesmo livro de
-- deduplicação dos webhooks, com uma origem só para todas as integrações.
ALTER TABLE public.webhook_events DROP CONSTRAINT IF EXISTS webhook_events_source_check;
ALTER TABLE public.webhook_events ADD CONSTRAINT webhook_events_source_check
    CHECK ((source = ANY (ARRAY['kommo'::text, 'uazapi'::text, 'noreply'::text, 'hook'::text, 'instagram'::text, 'integracao'::text])));
