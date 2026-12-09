-- O catálogo: os anúncios ativos de cada vendedor, para a IA consultar preço,
-- estoque e características sem ir ao Mercado Livre a cada pergunta.
--
-- Quem decide se o catálogo é usado é o núcleo (o interruptor mora lá). O
-- serviço só fica sabendo quando o núcleo pede o endereço: catalogo_usado_em
-- é essa última vez, e o catálogo só é mantido enquanto ela é recente — o
-- vendedor que nunca ligou o catálogo não custa uma varredura dos anúncios.
--
-- catalogo_ate é o prazo de quem está sincronizando (a réplica que morre no
-- meio devolve o trabalho quando ele vence) e, depois de uma falha, a espera
-- até a próxima tentativa.
ALTER TABLE integracao_mercadolivre.conexoes ADD COLUMN IF NOT EXISTS catalogo_usado_em timestamp with time zone;
ALTER TABLE integracao_mercadolivre.conexoes ADD COLUMN IF NOT EXISTS catalogo_sincronizado_em timestamp with time zone;
ALTER TABLE integracao_mercadolivre.conexoes ADD COLUMN IF NOT EXISTS catalogo_ate timestamp with time zone;
ALTER TABLE integracao_mercadolivre.conexoes ADD COLUMN IF NOT EXISTS catalogo_erro text DEFAULT ''::text NOT NULL;

-- busca é o título e as características sem acento, em minúsculas e no
-- singular: é contra ela que as palavras da consulta casam.
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.catalogo (
    conexao_id uuid NOT NULL,
    item_id text NOT NULL,
    titulo text DEFAULT ''::text NOT NULL,
    preco double precision,
    moeda text DEFAULT ''::text NOT NULL,
    estoque bigint,
    vendidos bigint,
    condicao text DEFAULT ''::text NOT NULL,
    status text DEFAULT ''::text NOT NULL,
    link text DEFAULT ''::text NOT NULL,
    miniatura text DEFAULT ''::text NOT NULL,
    atributos jsonb DEFAULT '[]'::jsonb NOT NULL,
    busca text DEFAULT ''::text NOT NULL,
    visto_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT catalogo_pkey PRIMARY KEY (conexao_id, item_id),
    CONSTRAINT catalogo_conexao_id_fkey FOREIGN KEY (conexao_id) REFERENCES integracao_mercadolivre.conexoes(id) ON DELETE CASCADE
);
