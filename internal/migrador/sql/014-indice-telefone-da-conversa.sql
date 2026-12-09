-- migrador: fora-de-transacao
-- Índice de telefone por conta em conversations.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Toda mensagem que chega procura a conversa pelo telefone, e a importação de
-- planilha procura milhares de uma vez — sem índice, cada busca varria as
-- conversas inteiras da conta. É índice, não coluna: o v1, que ainda lê esta
-- tabela, não percebe nada.
--
-- CONCURRENTLY para não travar a tabela em produção. Se o build falhar no meio,
-- o Postgres deixa um índice INVÁLIDO com este nome e o IF NOT EXISTS passa a
-- pular: nesse caso, DROP INDEX CONCURRENTLY idx_conversations_account_phone e
-- rode de novo.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_conversations_account_phone
    ON public.conversations USING btree (account_id, phone);
