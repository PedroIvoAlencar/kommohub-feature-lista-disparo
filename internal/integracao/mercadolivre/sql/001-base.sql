-- O schema do serviço do Mercado Livre. É dele e só dele: o núcleo nunca lê
-- estas tabelas, e este serviço nunca escreve nas do núcleo. A única ponte é
-- a FK para public.accounts — apagar a conta apaga o que o serviço guardava
-- dela (tokens inclusive), sem depender de alguém lembrar.
--
-- Aplicado pelo próprio serviço na partida (migrador com Destino próprio:
-- integracao_mercadolivre.migracoes_aplicadas, cadeado 7364502). Idempotente.
CREATE SCHEMA IF NOT EXISTS integracao_mercadolivre;

-- apps: o app que a conta cadastrou no DevCenter do Mercado Livre. Cada
-- cliente usa o seu. O segredo fica selado (AAD "app:<conta>").
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.apps (
    account_id uuid NOT NULL,
    client_id text NOT NULL,
    segredo bytea NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT apps_pkey PRIMARY KEY (account_id),
    CONSTRAINT apps_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE
);

-- conexoes: cada conta de vendedor autorizada. Os tokens ficam selados com o
-- id da conexão no AAD: um token copiado para outra linha não abre. O
-- refresh token do Mercado Livre roda a cada renovação — o novo é gravado na
-- mesma transação que lê o velho (ver tokens.go).
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.conexoes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    seller_id bigint NOT NULL,
    apelido text DEFAULT ''::text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    access bytea,
    refresh bytea,
    expira_em timestamp with time zone,
    renovado_em timestamp with time zone,
    status text DEFAULT 'conectada'::text NOT NULL,
    motivo text DEFAULT ''::text NOT NULL,
    conectada_em timestamp with time zone DEFAULT now() NOT NULL,
    ultima_notificacao_em timestamp with time zone,
    CONSTRAINT conexoes_pkey PRIMARY KEY (id),
    CONSTRAINT conexoes_account_id_seller_id_key UNIQUE (account_id, seller_id),
    CONSTRAINT conexoes_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT conexoes_status_check CHECK ((status = ANY (ARRAY['conectada'::text, 'expirada'::text, 'desconectada'::text])))
);
CREATE INDEX IF NOT EXISTS idx_conexoes_a_renovar ON integracao_mercadolivre.conexoes
    USING btree (expira_em) WHERE (status = 'conectada'::text);

-- oauth_pendentes: uma autorização em andamento. O state que vai ao Mercado
-- Livre é o nonce — aleatório, de uso único e com prazo —, e o verificador
-- PKCE nunca sai daqui.
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.oauth_pendentes (
    nonce text NOT NULL,
    account_id uuid NOT NULL,
    verificador text NOT NULL,
    expira_em timestamp with time zone NOT NULL,
    CONSTRAINT oauth_pendentes_pkey PRIMARY KEY (nonce),
    CONSTRAINT oauth_pendentes_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE
);

-- notificacoes: a caixa de entrada. O Mercado Livre exige 200 em 500 ms, então
-- a rota que recebe faz UM insert e responde; o trabalho de buscar o recurso e
-- avisar o núcleo é de outro laço. A reentrega do Mercado Livre traz o mesmo
-- "received" — é o que deduplica. Processar busca o estado ATUAL do recurso,
-- então duas notificações do mesmo recurso não fazem mal.
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.notificacoes (
    id bigserial NOT NULL,
    account_id uuid NOT NULL,
    seller_id bigint NOT NULL,
    topico text NOT NULL,
    recurso text NOT NULL,
    recebida_ml text DEFAULT ''::text NOT NULL,
    origem text DEFAULT 'webhook'::text NOT NULL,
    status text DEFAULT 'recebida'::text NOT NULL,
    tentativas integer DEFAULT 0 NOT NULL,
    proxima_em timestamp with time zone DEFAULT now() NOT NULL,
    reservada_ate timestamp with time zone,
    erro text DEFAULT ''::text NOT NULL,
    criada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT notificacoes_pkey PRIMARY KEY (id),
    CONSTRAINT notificacoes_unica UNIQUE (account_id, topico, recurso, recebida_ml),
    CONSTRAINT notificacoes_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT notificacoes_origem_check CHECK ((origem = ANY (ARRAY['webhook'::text, 'reconciliacao'::text]))),
    CONSTRAINT notificacoes_status_check CHECK ((status = ANY (ARRAY['recebida'::text, 'processada'::text, 'descartada'::text, 'falhou'::text])))
);
CREATE INDEX IF NOT EXISTS idx_notificacoes_a_processar ON integracao_mercadolivre.notificacoes
    USING btree (proxima_em) WHERE (status = ANY (ARRAY['recebida'::text, 'falhou'::text]));

-- eventos_saida: o que o serviço tem a dizer ao núcleo, guardado ANTES de
-- tentar dizer. Se o núcleo estiver fora (deploy, queda), o evento espera
-- aqui e é reentregue — o núcleo deduplica pelo id.
CREATE TABLE IF NOT EXISTS integracao_mercadolivre.eventos_saida (
    id text NOT NULL,
    account_id uuid NOT NULL,
    evento jsonb NOT NULL,
    status text DEFAULT 'pendente'::text NOT NULL,
    tentativas integer DEFAULT 0 NOT NULL,
    proxima_em timestamp with time zone DEFAULT now() NOT NULL,
    reservado_ate timestamp with time zone,
    erro text DEFAULT ''::text NOT NULL,
    criado_em timestamp with time zone DEFAULT now() NOT NULL,
    entregue_em timestamp with time zone,
    CONSTRAINT eventos_saida_pkey PRIMARY KEY (id),
    CONSTRAINT eventos_saida_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT eventos_saida_status_check CHECK ((status = ANY (ARRAY['pendente'::text, 'entregue'::text, 'recusado'::text])))
);
CREATE INDEX IF NOT EXISTS idx_eventos_saida_pendentes ON integracao_mercadolivre.eventos_saida
    USING btree (criado_em) WHERE (status = 'pendente'::text);
