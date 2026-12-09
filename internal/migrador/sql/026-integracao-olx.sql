-- A OLX como segunda integração (docs/plano-integracao-olx.md).
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- O lado do núcleo é o mesmo do Mercado Livre — integracoes_ativas,
-- integracao_contas e a conversa de integração —, só o nome da plataforma
-- entra nas listas. O chat da OLX é um canal como o do Mercado Livre: a
-- conversa e o card do comprador são da OLX, mesmo que ele também fale pelo
-- WhatsApp (decisão do cliente: os dois canais não se cruzam).
ALTER TABLE public.integracoes_ativas DROP CONSTRAINT IF EXISTS integracoes_ativas_integracao_check;
ALTER TABLE public.integracoes_ativas ADD CONSTRAINT integracoes_ativas_integracao_check
    CHECK ((integracao = ANY (ARRAY['mercadolivre'::text, 'olx'::text])));

ALTER TABLE public.integracao_contas DROP CONSTRAINT IF EXISTS integracao_contas_integracao_check;
ALTER TABLE public.integracao_contas ADD CONSTRAINT integracao_contas_integracao_check
    CHECK ((integracao = ANY (ARRAY['mercadolivre'::text, 'olx'::text])));

ALTER TABLE public.conversations DROP CONSTRAINT IF EXISTS conversations_canal_check;
ALTER TABLE public.conversations ADD CONSTRAINT conversations_canal_check
    CHECK ((canal = ANY (ARRAY['whatsapp'::text, 'instagram'::text, 'mercadolivre'::text, 'olx'::text])));
