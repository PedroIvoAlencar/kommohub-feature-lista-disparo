-- +goose Up

-- Catálogo de produtos: o que o agente pode MOSTRAR ao lead — foto, vídeo de
-- demonstração, tabela em PDF.
--
-- A mídia é referenciada por URL e não hospedada aqui. O provedor busca o
-- arquivo na hora do envio, o que evita um bucket e um ciclo de vida de arquivo
-- só para isto — em troca, a URL precisa ser pública e estável: link que expira
-- vira produto que some sem ninguém perceber.
--
-- A `description` não é enfeite. É o texto que o MODELO lê para decidir quando
-- enviar, exatamente como a descrição de uma ferramenta: "tabela de preços 2026,
-- envie quando pedirem valores" funciona; "tabela" não.
CREATE TABLE products (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    description text NOT NULL DEFAULT '',

    media_type text NOT NULL DEFAULT 'image'
        CHECK (media_type IN ('image', 'video', 'document')),
    media_url  text NOT NULL DEFAULT '',
    -- Arquivo enviado por nós: a chave é derivada da conta e o endereço só
    -- existe assinado, na hora do envio. media_url é o caminho alternativo, de
    -- quem já hospeda o arquivo em outro lugar.
    media_key  text NOT NULL DEFAULT '',
    media_name text NOT NULL DEFAULT '',
    caption    text NOT NULL DEFAULT '',
    -- Só o documento leva nome de arquivo; imagem e vídeo usam a legenda.
    file_name  text NOT NULL DEFAULT '',

    -- Inativo some do catálogo oferecido ao modelo sem ser apagado: produto de
    -- campanha volta no ano seguinte, e apagar leva junto a descrição que
    -- alguém levou tempo escrevendo.
    active boolean NOT NULL DEFAULT true,

    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- A pergunta do turno é sempre "quais produtos ativos desta conta?".
CREATE INDEX products_account_idx ON products (account_id, active, name);

CREATE TRIGGER products_set_updated_at
    BEFORE UPDATE ON products
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down
DROP TABLE IF EXISTS products;
