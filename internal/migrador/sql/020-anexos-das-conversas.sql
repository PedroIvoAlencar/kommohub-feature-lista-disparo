-- Anexos na conversa: imagem, vídeo e documento que a equipe manda pelo
-- painel e que o lead manda pelo WhatsApp ou pelo Instagram.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- media_name: o nome original do arquivo — é o que a bolha do documento
-- mostra e o nome com que ele é baixado.
--
-- idempotencia: a chave do envio pelo painel, uma por linha (<chave>:<i>).
-- Morava no external_id ("idem:..."), e ali ela tomava o lugar do id da Meta:
-- o eco do Instagram, que só traz o id, não achava a mensagem e virava uma
-- segunda. Com a chave na própria coluna, o external_id guarda o id do
-- provedor.
--
-- Sem índice novo: a busca pela chave é sempre dentro de uma conversa, e o
-- idx_messages_conversation já a cobre.
ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS media_name text DEFAULT ''::text NOT NULL;
ALTER TABLE public.messages ADD COLUMN IF NOT EXISTS idempotencia text DEFAULT ''::text NOT NULL;
