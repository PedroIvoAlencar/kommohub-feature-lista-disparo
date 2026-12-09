-- O pós-venda: as mensagens de cada venda (pacote).
--
-- pacotes: quem comprou e o quê, por pacote. Desde 2026 o Mercado Livre põe um
-- agente no meio da conversa e a mensagem chega com o id DELE, não o do
-- comprador — quem comprou se lê no pacote, e uma vez basta: o comprador de
-- uma venda não muda.
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.pacotes (
    pack_id text NOT NULL,
    comprador_id bigint NOT NULL,
    apelido text DEFAULT ''::text NOT NULL,
    pedido_id text DEFAULT ''::text NOT NULL,
    item_id text DEFAULT ''::text NOT NULL,
    titulo text DEFAULT ''::text NOT NULL,
    total double precision,
    moeda text DEFAULT ''::text NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT pacotes_pkey PRIMARY KEY (pack_id)
);
