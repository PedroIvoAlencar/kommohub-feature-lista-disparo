-- Cadastro de leads e contatos pelo painel.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- conversations.email: o contato ganha e-mail. No painel, lead e contato são
-- a mesma pessoa (uma conversa por telefone); o e-mail é dela.
--
-- imported_leads.origin: a tabela passa a guardar todo lead que nasceu no
-- painel sem ter escrito — da planilha ('import') ou cadastrado à mão
-- ('manual'). É o que dá ao lead cadastrado o mesmo ciclo do importado sem
-- código novo: fora do inbox e das automações por tempo até escrever, e o card
-- do Kommo no primeiro contato. A origem é coluna, não "import_id nulo": a FK
-- da importação é SET NULL, e um lead importado passaria a parecer manual.
ALTER TABLE public.conversations ADD COLUMN IF NOT EXISTS email text DEFAULT ''::text NOT NULL;

ALTER TABLE public.imported_leads ADD COLUMN IF NOT EXISTS origin text DEFAULT 'import'::text NOT NULL;
ALTER TABLE public.imported_leads DROP CONSTRAINT IF EXISTS imported_leads_origin_check;
ALTER TABLE public.imported_leads ADD CONSTRAINT imported_leads_origin_check
    CHECK ((origin = ANY (ARRAY['import'::text, 'manual'::text])));
