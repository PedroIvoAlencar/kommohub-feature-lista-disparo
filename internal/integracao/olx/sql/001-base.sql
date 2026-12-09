-- O schema do serviço da OLX. É dele e só dele: o núcleo nunca lê estas
-- tabelas, e este serviço nunca escreve nas do núcleo. A única ponte é a FK
-- para public.accounts — apagar a conta apaga o que o serviço guardava dela
-- (tokens inclusive), sem depender de alguém lembrar.
--
-- Aplicado pelo próprio serviço na partida (migrador com Destino próprio:
-- integracao_olx.migracoes_aplicadas, cadeado 7364503). Idempotente.
CREATE SCHEMA IF NOT EXISTS integracao_olx;

-- apps: o app que a conta cadastrou na OLX (por e-mail ao suporte do
-- integrador). Cada cliente usa o seu. O segredo fica selado (AAD
-- "app:<conta>").
CREATE TABLE IF NOT EXISTS integracao_olx.apps (
    account_id uuid NOT NULL,
    client_id text NOT NULL,
    segredo bytea NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT apps_pkey PRIMARY KEY (account_id),
    CONSTRAINT apps_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE
);

-- conexoes: cada vendedor autorizado. A OLX não dá id de usuário, só nome e
-- e-mail: externo é o hash do e-mail, que identifica o vendedor sem pôr o
-- e-mail em toda rota e todo log.
--
-- O access token da OLX não tem validade documentada nem renovação: vale até
-- a OLX recusar (401), e aí a conexão expira e o vendedor reconecta.
--
-- Os webhooks não são assinados pela OLX: o que os autentica é o segredo na
-- URL de cada conexão (selado para remontar a URL ao recadastrar, e com o
-- hash para achar a conexão a cada entrega) e, no lead e no status de
-- anúncio, o token que a OLX devolve no Authorization. lead_config e
-- anuncio_config são os ids que a OLX deu aos cadastros — é por eles que se
-- desfaz. webhooks_erro é o que a OLX recusou na última tentativa.
CREATE TABLE IF NOT EXISTS integracao_olx.conexoes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    externo text NOT NULL,
    email text DEFAULT ''::text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    access bytea,
    segredo_url bytea NOT NULL,
    segredo_hash text NOT NULL,
    token_webhook bytea NOT NULL,
    chat_ativo boolean DEFAULT false NOT NULL,
    lead_config text DEFAULT ''::text NOT NULL,
    anuncio_config text DEFAULT ''::text NOT NULL,
    webhooks_erro text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'conectada'::text NOT NULL,
    motivo text DEFAULT ''::text NOT NULL,
    conectada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT conexoes_pkey PRIMARY KEY (id),
    CONSTRAINT conexoes_account_id_externo_key UNIQUE (account_id, externo),
    CONSTRAINT conexoes_segredo_hash_key UNIQUE (segredo_hash),
    CONSTRAINT conexoes_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT conexoes_status_check CHECK ((status = ANY (ARRAY['conectada'::text, 'expirada'::text, 'desconectada'::text])))
);

-- oauth_pendentes: uma autorização em andamento. O state que vai à OLX é o
-- nonce — aleatório, de uso único e com prazo. A OLX não documenta PKCE.
CREATE TABLE IF NOT EXISTS integracao_olx.oauth_pendentes (
    nonce text NOT NULL,
    account_id uuid NOT NULL,
    expira_em timestamp with time zone NOT NULL,
    CONSTRAINT oauth_pendentes_pkey PRIMARY KEY (nonce),
    CONSTRAINT oauth_pendentes_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE
);

-- entradas: a caixa de entrada — o que os três webhooks entregaram, como
-- chegou. A rota que recebe faz UM insert e responde: a OLX dá 5 s ao lead e
-- não reenvia, então nada de buscar, decidir ou falar com o núcleo antes de
-- responder. chave deduplica (o messageId do chat, o externalId do lead, o
-- hash do corpo quando falta). corpo é texto, não jsonb: um corpo que não for
-- JSON válido ainda fica guardado para alguém olhar.
CREATE TABLE IF NOT EXISTS integracao_olx.entradas (
    id bigserial NOT NULL,
    account_id uuid NOT NULL,
    conexao_id uuid NOT NULL,
    tipo text NOT NULL,
    chave text NOT NULL,
    corpo text NOT NULL,
    status text DEFAULT 'recebida'::text NOT NULL,
    tentativas integer DEFAULT 0 NOT NULL,
    proxima_em timestamp with time zone DEFAULT now() NOT NULL,
    reservada_ate timestamp with time zone,
    erro text DEFAULT ''::text NOT NULL,
    criada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT entradas_pkey PRIMARY KEY (id),
    CONSTRAINT entradas_unica UNIQUE (conexao_id, tipo, chave),
    CONSTRAINT entradas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT entradas_conexao_id_fkey FOREIGN KEY (conexao_id) REFERENCES integracao_olx.conexoes(id) ON DELETE CASCADE,
    CONSTRAINT entradas_tipo_check CHECK ((tipo = ANY (ARRAY['chat'::text, 'lead'::text, 'anuncio'::text]))),
    CONSTRAINT entradas_status_check CHECK ((status = ANY (ARRAY['recebida'::text, 'processada'::text, 'descartada'::text, 'falhou'::text])))
);
CREATE INDEX IF NOT EXISTS idx_entradas_a_processar ON integracao_olx.entradas
    USING btree (proxima_em) WHERE (status = ANY (ARRAY['recebida'::text, 'falhou'::text]));

-- eventos_saida: o que o serviço tem a dizer ao núcleo, guardado ANTES de
-- tentar dizer. Se o núcleo estiver fora (deploy, queda), o evento espera
-- aqui e é reentregue — o núcleo deduplica pelo id.
CREATE TABLE IF NOT EXISTS integracao_olx.eventos_saida (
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
CREATE INDEX IF NOT EXISTS idx_eventos_saida_pendentes ON integracao_olx.eventos_saida
    USING btree (criado_em) WHERE (status = 'pendente'::text);
