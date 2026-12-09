-- Vários números de WhatsApp por conta.
--
-- Roda no schema de PRODUÇÃO (o do v1). É idempotente: repetir não faz nada.
--
-- Por que estas duas mudanças e nenhuma outra:
--
--   A tabela whatsapp_instances JÁ EXISTE e já tem account_id, name, phone,
--   status e um token_ref que nasceu vazio (o token real foi parar em
--   credentials). Ou seja: o lugar dos números já estava pronto — o que
--   impedia mais de um era a restrição de unicidade abaixo, e não a falta de
--   modelo.
--
--   O token de cada número passa a morar em whatsapp_instances.token_ref,
--   cifrado com a mesma chave do resto. Isso contorna o
--   credentials_account_id_kind_key UNIQUE (account_id, kind), que só deixaria
--   guardar UM uazapi_instance por conta. A URL do servidor e o admin token
--   continuam em credentials, por conta, porque são do SERVIDOR uazapi — um
--   servidor, N instâncias.
--
-- O que NÃO é feito aqui, de propósito: nenhum ALTER TABLE em tabela que a v1
-- lê. Coluna nova em conversations quebraria a v1 se ela mapear por posição, e
-- o banco não tem backup. Por isso o vínculo conversa→número vive numa tabela
-- nova, que a v1 nunca vai enxergar.

-- 1) A conta deixa de ser limitada a um número.
--
-- Remover restrição não mexe em coluna nem reescreve linha — é o DDL mais
-- barato e mais reversível que existe (recriar a restrição desfaz, desde que
-- não haja duas linhas para a mesma conta).
ALTER TABLE public.whatsapp_instances
    DROP CONSTRAINT IF EXISTS whatsapp_instances_account_id_key;

-- No lugar dela, unicidade por NOME dentro da conta: dois números podem
-- coexistir, dois "Comercial" não. É o que faz o operador conseguir distinguir
-- um do outro na tela.
CREATE UNIQUE INDEX IF NOT EXISTS whatsapp_instances_account_name_key
    ON public.whatsapp_instances (account_id, name);

-- A primeira versão desta DDL também tornava o TELEFONE único por conta
-- (whatsapp_instances_account_phone_key, parcial em phone <> ''). A produção
-- nunca teve esse índice — o schema extraído do RDS em 21/09/2026 não o tem —,
-- nenhum código depende dele, e criá-lo agora falharia em qualquer base com
-- número repetido, travando o deploy. O migrador reproduz o que a produção É:
-- se a unicidade do telefone for desejada, ela entra numa migration nova,
-- depois de limpar as duplicatas.

-- 2) De qual número veio cada conversa.
--
-- Tabela à parte em vez de coluna em conversations: a v1 continua viva no
-- mesmo banco, e o que ela não conhece não pode quebrá-la.
--
-- A ausência de linha é um estado legítimo e comum — é toda a base criada
-- antes disto, quando havia um número só. Quem lê trata como "o número
-- principal da conta".
CREATE TABLE IF NOT EXISTS public.conversation_instances (
    conversation_id uuid PRIMARY KEY
        REFERENCES public.conversations(id) ON DELETE CASCADE,
    instance_id uuid NOT NULL
        REFERENCES public.whatsapp_instances(id) ON DELETE CASCADE,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

-- Para responder "quais conversas são deste número" sem varrer a tabela.
CREATE INDEX IF NOT EXISTS idx_conversation_instances_instance
    ON public.conversation_instances (instance_id);
