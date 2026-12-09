-- As perguntas dos anúncios.
--
-- envios: cada resposta que o KommoHub mandou, pela chave de idempotência do
-- núcleo. Serve a duas coisas: o mesmo pedido duas vezes não responde duas
-- vezes (a resposta a uma pergunta é definitiva), e a notificação que o
-- próprio envio provoca não volta ao núcleo como "respondida fora".
-- A linha nasce ANTES da chamada ao Mercado Livre ('enviando'): a notificação
-- pode chegar antes de a chamada voltar.
--
-- compradores e anuncios: o que a pergunta referencia, guardado por pouco
-- tempo. Uma pergunta nova não pode custar três chamadas quando o anúncio e o
-- comprador já foram vistos há minutos.
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.envios (
    account_id uuid NOT NULL,
    idempotencia text NOT NULL,
    conexao_id uuid NOT NULL,
    thread_tipo text NOT NULL,
    thread_id text NOT NULL,
    texto text NOT NULL,
    status text DEFAULT 'enviando'::text NOT NULL,
    id_externo text DEFAULT ''::text NOT NULL,
    erro text DEFAULT ''::text NOT NULL,
    criado_em timestamp with time zone DEFAULT now() NOT NULL,
    enviado_em timestamp with time zone,
    CONSTRAINT envios_pkey PRIMARY KEY (account_id, idempotencia),
    CONSTRAINT envios_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT envios_conexao_id_fkey FOREIGN KEY (conexao_id) REFERENCES integracao_mercadolivre.conexoes(id) ON DELETE CASCADE,
    CONSTRAINT envios_status_check CHECK ((status = ANY (ARRAY['enviando'::text, 'enviado'::text, 'falhou'::text])))
);
CREATE INDEX IF NOT EXISTS idx_envios_thread ON integracao_mercadolivre.envios
    USING btree (conexao_id, thread_tipo, thread_id);

CREATE TABLE IF NOT EXISTS integracao_mercadolivre.compradores (
    user_id bigint NOT NULL,
    apelido text DEFAULT ''::text NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT compradores_pkey PRIMARY KEY (user_id)
);

CREATE TABLE IF NOT EXISTS integracao_mercadolivre.anuncios (
    item_id text NOT NULL,
    titulo text DEFAULT ''::text NOT NULL,
    preco double precision,
    moeda text DEFAULT ''::text NOT NULL,
    estoque bigint,
    link text DEFAULT ''::text NOT NULL,
    miniatura text DEFAULT ''::text NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT anuncios_pkey PRIMARY KEY (item_id)
);
