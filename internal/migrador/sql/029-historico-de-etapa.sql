-- Histórico de etapa: por onde cada lead passou no funil, quando e por quem.
-- É a base da Máquina de Vendas (conversão por etapa, tempo até ganhar), e
-- grava em TODAS as contas desde já: o histórico não se reconstrói depois.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Por que trigger, o primeiro do schema: a etapa da conversa é gravada por
-- vários caminhos (webhook do Kommo, IA, automação, CRM nativo, importação,
-- primeiro contato, card das integrações, a varredura). Um trigger não esquece
-- nenhum deles, nem o próximo que alguém escrever.
--
-- Quem moveu chega pela transação: o código faz set_config local de
-- kommohub.origem_etapa (e kommohub.usuario_etapa, no movimento do painel)
-- antes de gravar. Sem isso, a origem é "entrada" quando o lead ganha a
-- primeira etapa e "desconhecida" no resto.
--
-- O movimento guarda os NOMES (é o que a conversa guarda) e o id da etapa
-- resolvido no momento: renomear a etapa depois não quebra o histórico.
CREATE TABLE IF NOT EXISTS public.movimentos_de_etapa (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    funil_de text DEFAULT ''::text NOT NULL,
    etapa_de text DEFAULT ''::text NOT NULL,
    funil_para text DEFAULT ''::text NOT NULL,
    etapa_para text DEFAULT ''::text NOT NULL,
    etapa_de_id uuid,
    etapa_para_id uuid,
    origem text NOT NULL,
    user_id uuid,
    em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT movimentos_de_etapa_pkey PRIMARY KEY (id),
    CONSTRAINT movimentos_de_etapa_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT movimentos_de_etapa_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE,
    CONSTRAINT movimentos_de_etapa_etapa_de_id_fkey FOREIGN KEY (etapa_de_id) REFERENCES public.pipeline_stages(id) ON DELETE SET NULL,
    CONSTRAINT movimentos_de_etapa_etapa_para_id_fkey FOREIGN KEY (etapa_para_id) REFERENCES public.pipeline_stages(id) ON DELETE SET NULL,
    CONSTRAINT movimentos_de_etapa_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE SET NULL,
    CONSTRAINT movimentos_de_etapa_origem_check CHECK ((origem = ANY (ARRAY['entrada'::text, 'kommo'::text, 'ia'::text, 'automacao'::text, 'painel'::text, 'importacao'::text, 'integracao'::text, 'desconhecida'::text])))
);

CREATE INDEX IF NOT EXISTS idx_movimentos_de_etapa_conta ON public.movimentos_de_etapa
    USING btree (account_id, em);
CREATE INDEX IF NOT EXISTS idx_movimentos_de_etapa_conversa ON public.movimentos_de_etapa
    USING btree (conversation_id, em);

-- O registro nunca derruba a gravação da etapa: qualquer erro aqui vira aviso
-- no log do Postgres e a conversa muda de etapa mesmo assim. Perder uma linha
-- de histórico é ruim; recusar o movimento do lead é pior.
CREATE OR REPLACE FUNCTION public.registrar_movimento_de_etapa() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_origem text := coalesce(current_setting('kommohub.origem_etapa', true), '');
    v_funil_de text := '';
    v_etapa_de text := '';
BEGIN
    IF TG_OP = 'UPDATE' THEN
        v_funil_de := OLD.funnel;
        v_etapa_de := OLD.stage;
    END IF;
    IF v_origem NOT IN ('kommo', 'ia', 'automacao', 'painel', 'importacao', 'integracao') THEN
        v_origem := CASE WHEN v_funil_de = '' AND v_etapa_de = '' THEN 'entrada' ELSE 'desconhecida' END;
    END IF;
    BEGIN
        INSERT INTO public.movimentos_de_etapa
            (account_id, conversation_id, funil_de, etapa_de, funil_para, etapa_para,
             etapa_de_id, etapa_para_id, origem, user_id, em)
        VALUES (
            NEW.account_id, NEW.id, v_funil_de, v_etapa_de, NEW.funnel, NEW.stage,
            (SELECT s.id FROM public.pipeline_stages s JOIN public.pipelines p ON p.id = s.pipeline_id
              WHERE s.account_id = NEW.account_id AND p.name = v_funil_de AND s.name = v_etapa_de
              ORDER BY s.sort LIMIT 1),
            (SELECT s.id FROM public.pipeline_stages s JOIN public.pipelines p ON p.id = s.pipeline_id
              WHERE s.account_id = NEW.account_id AND p.name = NEW.funnel AND s.name = NEW.stage
              ORDER BY s.sort LIMIT 1),
            v_origem,
            nullif(current_setting('kommohub.usuario_etapa', true), '')::uuid,
            -- O relógio, não o início da transação: a importação cria o lead e
            -- grava a etapa no mesmo lote, e o caminho precisa da ordem real.
            clock_timestamp());
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'movimento de etapa da conversa % não registrado: %', NEW.id, SQLERRM;
    END;
    RETURN NULL;
END
$$;

DROP TRIGGER IF EXISTS movimento_ao_entrar_no_funil ON public.conversations;
CREATE TRIGGER movimento_ao_entrar_no_funil AFTER INSERT ON public.conversations
    FOR EACH ROW WHEN (((new.funnel <> ''::text) OR (new.stage <> ''::text)))
    EXECUTE FUNCTION public.registrar_movimento_de_etapa();

DROP TRIGGER IF EXISTS movimento_ao_mudar_de_etapa ON public.conversations;
CREATE TRIGGER movimento_ao_mudar_de_etapa AFTER UPDATE OF funnel, stage ON public.conversations
    FOR EACH ROW WHEN (((old.funnel IS DISTINCT FROM new.funnel) OR (old.stage IS DISTINCT FROM new.stage)))
    EXECUTE FUNCTION public.registrar_movimento_de_etapa();
