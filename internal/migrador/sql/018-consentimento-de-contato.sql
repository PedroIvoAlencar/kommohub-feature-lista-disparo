-- Consentimento para mensagem proativa.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- A política do WhatsApp exige que a pessoa tenha dado o número E autorizado
-- mensagens. Quem escreveu para a conta autorizou conversar (não precisa de
-- coluna: é a própria mensagem dele). Para quem nunca escreveu — veio de
-- planilha ou do cadastro —, a autorização é marcada aqui, com a origem.
--
-- optout_em: quando o lead mandou a palavra de parar. Vale até ele escrever de
-- novo; enquanto valer, nenhuma mensagem automática sai para ele.
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS contato_autorizado_em timestamp with time zone;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS contato_autorizado_origem text DEFAULT ''::text NOT NULL;
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS optout_em timestamp with time zone;
ALTER TABLE public.conversations DROP CONSTRAINT IF EXISTS conversations_contato_autorizado_origem_check;
ALTER TABLE public.conversations ADD CONSTRAINT conversations_contato_autorizado_origem_check
    CHECK ((contato_autorizado_origem = ANY (ARRAY[''::text, 'planilha'::text, 'cadastro'::text])));
