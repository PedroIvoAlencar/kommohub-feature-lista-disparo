-- Fila e ritmo dos envios automáticos.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente. Tabelas só da v2.
--
-- envios_automaticos: todo envio automático para lead (passo de cadência,
-- mensagem de automação) entra aqui em vez de sair na hora. Um despachante por
-- processo da API tira um de cada vez por número, no ritmo do número. A chave
-- única torna o enfileiramento idempotente (a rotina que roda de novo não
-- duplica), e o status 'incerto' é o que garante no máximo um envio: o item
-- que ficou em 'enviando' quando o processo caiu não é reenviado.
--
-- ritmo_dos_numeros: a configuração e o estado de cada número ('principal'
-- é o número da conta, os demais são whatsapp_instances.id). A vez de enviar
-- é reivindicada com um UPDATE atômico em proximo_envio_em: dois processos
-- (deploy sobreposto) nunca enviam pelo mesmo número ao mesmo tempo.
CREATE TABLE IF NOT EXISTS public.envios_automaticos (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    numero text NOT NULL,
    conversation_id uuid NOT NULL,
    origem text NOT NULL,
    referencia text DEFAULT ''::text NOT NULL,
    chave text NOT NULL,
    texto text NOT NULL,
    prioridade smallint DEFAULT 1 NOT NULL,
    status text DEFAULT 'fila'::text NOT NULL,
    motivo text DEFAULT ''::text NOT NULL,
    lease_ate timestamp with time zone,
    mensagem_externa text DEFAULT ''::text NOT NULL,
    criado_em timestamp with time zone DEFAULT now() NOT NULL,
    enviado_em timestamp with time zone,
    CONSTRAINT envios_automaticos_pkey PRIMARY KEY (id),
    CONSTRAINT envios_automaticos_chave_key UNIQUE (chave),
    CONSTRAINT envios_automaticos_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT envios_automaticos_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE,
    CONSTRAINT envios_automaticos_origem_check CHECK ((origem = ANY (ARRAY['cadencia'::text, 'automacao'::text, 'disparo'::text]))),
    CONSTRAINT envios_automaticos_prioridade_check CHECK ((prioridade = ANY (ARRAY[0, 1]))),
    CONSTRAINT envios_automaticos_status_check CHECK ((status = ANY (ARRAY['fila'::text, 'enviando'::text, 'enviado'::text, 'falhou'::text, 'cancelado'::text, 'incerto'::text])))
);

CREATE INDEX IF NOT EXISTS idx_envios_automaticos_fila ON public.envios_automaticos USING btree (account_id, numero, prioridade, criado_em) WHERE (status = 'fila'::text);
CREATE INDEX IF NOT EXISTS idx_envios_automaticos_enviados ON public.envios_automaticos USING btree (account_id, numero, enviado_em) WHERE (status = 'enviado'::text);
CREATE INDEX IF NOT EXISTS idx_envios_automaticos_enviando ON public.envios_automaticos USING btree (lease_ate) WHERE (status = 'enviando'::text);

CREATE TABLE IF NOT EXISTS public.ritmo_dos_numeros (
    account_id uuid NOT NULL,
    numero text NOT NULL,
    intervalo_min_s integer DEFAULT 60 NOT NULL,
    intervalo_max_s integer DEFAULT 180 NOT NULL,
    teto_hora integer DEFAULT 30 NOT NULL,
    teto_dia integer DEFAULT 200 NOT NULL,
    janela_inicio_min integer DEFAULT 480 NOT NULL,
    janela_fim_min integer DEFAULT 1200 NOT NULL,
    dias integer[] DEFAULT '{1,2,3,4,5,6}'::integer[] NOT NULL,
    proximo_envio_em timestamp with time zone,
    pausado_ate timestamp with time zone,
    pausa_motivo text DEFAULT ''::text NOT NULL,
    falhas_seguidas integer DEFAULT 0 NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT ritmo_dos_numeros_pkey PRIMARY KEY (account_id, numero),
    CONSTRAINT ritmo_dos_numeros_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE
);
