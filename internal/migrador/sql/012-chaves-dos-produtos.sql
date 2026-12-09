-- A chave primária e a chave estrangeira de products.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- A base antiga (docs/schema-producao-v1.sql, a de instalação nova) tem a
-- tabela products SEM chave nenhuma — a 006 não a recria porque ela já existe.
-- A produção tem as duas. Sem a PK, um produto repetido passaria; sem a FK, o
-- produto de uma conta apagada ficaria órfão para sempre.
--
-- Condicional porque CONSTRAINT não tem IF NOT EXISTS. E a FK entra primeiro
-- NOT VALID e só depois é validada, à parte: numa base que já tenha produto
-- órfão, validar falharia e travaria o deploy. Nesse caso ela fica valendo
-- para as linhas novas, e o aviso diz que há órfãos a limpar — limpar dado de
-- cliente não é trabalho de migration.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.products'::regclass AND contype = 'p'
    ) THEN
        ALTER TABLE public.products ADD CONSTRAINT products_pkey PRIMARY KEY (id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.products'::regclass AND conname = 'products_account_id_fkey'
    ) THEN
        ALTER TABLE public.products ADD CONSTRAINT products_account_id_fkey
            FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE NOT VALID;
        BEGIN
            ALTER TABLE public.products VALIDATE CONSTRAINT products_account_id_fkey;
        EXCEPTION WHEN foreign_key_violation THEN
            RAISE WARNING 'products tem produto de conta que não existe mais: a chave estrangeira vale para linhas novas; limpe os órfãos e rode VALIDATE CONSTRAINT products_account_id_fkey';
        END;
    END IF;
END
$$;
