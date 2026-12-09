-- Chaves de API: o jeito de um sistema de fora integrar com uma conta sem
-- guardar a senha de alguém do painel.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- hash: sha256 da chave. A chave em si nunca é guardada — ela aparece uma vez,
-- na resposta de quem a criou; 32 bytes aleatórios dispensam hash lento.
-- dica: os últimos caracteres, para o painel mostrar qual chave é qual.
--
-- criada_por: a chave age em nome de quem a criou. Apagar esse usuário apaga
-- a chave junto; tirar o acesso dele à conta faz a chave parar na autorização.
--
-- Revogar marca revogada_em em vez de apagar: o registro de que a chave
-- existiu e de quando foi usada pela última vez sobrevive à revogação.
CREATE TABLE IF NOT EXISTS public.chaves_api (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    nome text NOT NULL,
    papel text NOT NULL,
    hash bytea NOT NULL,
    dica text NOT NULL,
    criada_por uuid NOT NULL,
    criada_em timestamp with time zone DEFAULT now() NOT NULL,
    ultimo_uso_em timestamp with time zone,
    revogada_em timestamp with time zone,
    CONSTRAINT chaves_api_pkey PRIMARY KEY (id),
    CONSTRAINT chaves_api_hash_key UNIQUE (hash),
    CONSTRAINT chaves_api_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT chaves_api_criada_por_fkey FOREIGN KEY (criada_por) REFERENCES public.users(id) ON DELETE CASCADE,
    CONSTRAINT chaves_api_papel_check CHECK ((papel = ANY (ARRAY['operator'::text, 'viewer'::text])))
);

CREATE INDEX IF NOT EXISTS idx_chaves_api_ativas ON public.chaves_api
    USING btree (account_id) WHERE (revogada_em IS NULL);
