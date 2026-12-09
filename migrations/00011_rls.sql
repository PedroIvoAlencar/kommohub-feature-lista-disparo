-- Row-Level Security: a segunda barreira do isolamento multi-tenant.
--
-- ============================================================================
-- CONTRATO COM A APLICAÇÃO — leia antes de mexer em qualquer query
-- ============================================================================
--
-- A aplicação conecta como o role `kommohub_app`, que **não tem BYPASSRLS** e
-- **não é dono de nenhuma tabela**. No início de toda transação que toca dados
-- de tenant, ela executa:
--
--     BEGIN;
--       SET LOCAL app.current_account = '018f…';   -- conta resolvida do JWT
--       SET LOCAL app.current_user_id = '018f…';   -- usuário autenticado
--       …
--     COMMIT;
--
-- `SET LOCAL` (e não `SET`) é obrigatório: o escopo morre no fim da transação e
-- a conexão volta limpa para o pool. Um `SET` normal vazaria o contexto da conta
-- A para o próximo request, que pode ser da conta B — exatamente o bug que este
-- arquivo existe para tornar impossível.
--
-- Esquecer o `SET LOCAL` não abre o banco: `app_current_account()` devolve NULL,
-- `account_id = NULL` é sempre unknown, e a transação enxerga **zero linhas**.
-- Falha fechada, que é o comportamento correto.
--
-- Por que RLS se as queries já filtram por account_id? Porque um `WHERE`
-- esquecido em uma query nova, num JOIN, ou num relatório escrito às pressas é
-- questão de tempo — e o custo desse bug aqui é vazar a conversa de um cliente
-- para outro. RLS transforma um bug de aplicação em zero linhas em vez de num
-- incidente de privacidade.
--
-- ----------------------------------------------------------------------------
-- O que NÃO tem RLS, e por quê
-- ----------------------------------------------------------------------------
-- `orgs`, `users`, `refresh_tokens`, `password_resets` e `accounts` são tabelas
-- de **plano de controle**: a sessão precisa lê-las *antes* de existir um
-- contexto de conta (login, refresh, o seletor de contas do painel). Uma policy
-- sobre elas ou seria contornável por construção, ou tornaria o login
-- impossível. O isolamento dessas cinco é responsabilidade do domínio Go, que
-- resolve `(user, account) → role` e é a única porta de entrada.
--
-- Tudo que tem `account_id` — ou seja, todo dado de cliente — tem RLS.

-- +goose Up

-- ---------------------------------------------------------------- helpers

-- Devolve a conta corrente da transação, ou NULL se não foi setada.
-- O segundo argumento `true` de current_setting significa "não estoure se a GUC
-- não existe"; o nullif trata o caso da string vazia.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app_current_account() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT nullif(current_setting('app.current_account', true), '')::uuid;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app_current_user() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT nullif(current_setting('app.current_user_id', true), '')::uuid;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION app_current_account() IS
    'Conta da transação corrente (SET LOCAL app.current_account). NULL = nenhuma linha visível.';

-- ---------------------------------------------------------------- roles

-- `kommohub_app` — o role da API e do worker no caminho de tenant.
-- Sem BYPASSRLS, sem SUPERUSER, sem CREATEROLE, e não é dono de nada: as três
-- formas de escapar de uma policy no Postgres.
--
-- A senha NÃO é definida aqui de propósito. Em produção o RDS usa autenticação
-- IAM; em dev o docker-compose roda
--     ALTER ROLE kommohub_app WITH PASSWORD '…';
-- Migration não é lugar de segredo.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_app') THEN
        CREATE ROLE kommohub_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOINHERIT;
    ELSE
        ALTER ROLE kommohub_app NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    END IF;
END
$$;
-- +goose StatementEnd

-- `kommohub_migrator` — role de migração e de manutenção.
-- Também **sem BYPASSRLS**: em vez de um superpoder implícito, ele tem uma
-- policy de escape explícita, que aparece em `pg_policies` e é auditável. É
-- também o role dos jobs que varrem várias contas de uma vez (relay do outbox,
-- tick de cadência, expurgo de partição), onde não existe "a conta corrente".
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_migrator') THEN
        CREATE ROLE kommohub_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOINHERIT;
    ELSE
        ALTER ROLE kommohub_migrator NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    END IF;
END
$$;
-- +goose StatementEnd

-- (Sem `COMMENT ON ROLE`: comentar um role exige superusuário, e a migration
--  precisa rodar com um role comum no RDS.)

-- ---------------------------------------------------------------- grants

GRANT USAGE ON SCHEMA public TO kommohub_app, kommohub_migrator;

GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES    IN SCHEMA public TO kommohub_app, kommohub_migrator;
GRANT USAGE, SELECT                  ON ALL SEQUENCES IN SCHEMA public TO kommohub_app, kommohub_migrator;
GRANT EXECUTE                        ON ALL FUNCTIONS IN SCHEMA public TO kommohub_app, kommohub_migrator;

-- Tabelas criadas depois desta migration (partições novas de `messages`, tabelas
-- de migrations futuras) já nascem acessíveis.
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO kommohub_app, kommohub_migrator;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO kommohub_app, kommohub_migrator;

-- `audit_log` é append-only para a aplicação: quem é auditado não reescreve a
-- própria auditoria. Isto é privilégio, não policy — mais forte e mais simples.
REVOKE UPDATE, DELETE ON audit_log FROM kommohub_app;

-- Nenhum GRANT de CREATE no schema é concedido acima: a aplicação lê e escreve
-- dados, nunca altera o próprio schema. (No PostgreSQL 15+ o schema `public`
-- também já não concede CREATE a PUBLIC por padrão.)

-- ---------------------------------------------------------------- policies

-- Aplica a policy padrão a toda tabela (ou partição) do schema `public` que
-- tenha uma coluna `account_id`. O loop existe para que uma tabela nova não
-- possa ser esquecida — e para cobrir as partições de `messages`, que são
-- tabelas de verdade e precisam de RLS própria caso alguém as consulte direto.
--
-- `memberships` e `audit_log` ficam de fora: têm regras próprias, logo abaixo.
--
-- Nota sobre FORCE: NÃO usamos `FORCE ROW LEVEL SECURITY`. O dono das tabelas
-- (o role que roda as migrations) continua ignorando as policies, que é o que
-- permite rodar o seed, um backfill ou um DELETE de suporte sem contorcionismo.
-- `kommohub_app` não é dono de nada, então para ele o RLS é inescapável.
-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOR t IN
        SELECT c.relname
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        JOIN pg_attribute a ON a.attrelid = c.oid
                           AND a.attname = 'account_id'
                           AND a.attnum > 0
                           AND NOT a.attisdropped
        WHERE n.nspname = 'public'
          AND c.relkind IN ('r', 'p')
          AND c.relname NOT IN ('memberships', 'audit_log')
        ORDER BY c.relname
    LOOP
        EXECUTE format('ALTER TABLE public.%I ENABLE ROW LEVEL SECURITY', t);

        EXECUTE format($p$
            CREATE POLICY tenant_isolation ON public.%I
                FOR ALL TO kommohub_app
                USING (account_id = app_current_account())
                WITH CHECK (account_id = app_current_account())
        $p$, t);

        EXECUTE format($p$
            CREATE POLICY platform_escape ON public.%I
                FOR ALL TO kommohub_migrator
                USING (true) WITH CHECK (true)
        $p$, t);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- `memberships` é a exceção necessária: o seletor de contas do painel precisa
-- responder "quais contas este usuário tem?" **antes** de existir uma conta
-- corrente. Por isso a policy também aceita as linhas do próprio usuário.
-- A escrita continua exigindo contexto de conta — gerenciar o time é sempre uma
-- operação dentro de uma conta. (No wizard de criação, a aplicação gera o UUID
-- v7 da conta e já faz `SET LOCAL app.current_account` antes de inserir o
-- membership, então o fluxo fecha sem afrouxar a regra.)
ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON memberships
    FOR ALL TO kommohub_app
    USING (account_id = app_current_account() OR user_id = app_current_user())
    WITH CHECK (account_id = app_current_account());

CREATE POLICY platform_escape ON memberships
    FOR ALL TO kommohub_migrator
    USING (true) WITH CHECK (true);

-- `audit_log` tem `account_id` NULLABLE: eventos de plataforma (login, reset de
-- senha, criação de usuário) não pertencem a conta nenhuma. A leitura segue a
-- regra normal — logo, um tenant nunca vê os eventos de plataforma — mas a
-- escrita aceita NULL, para que o caminho de autenticação, que roda sem conta
-- corrente, consiga registrar.
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON audit_log
    FOR ALL TO kommohub_app
    USING (account_id = app_current_account())
    WITH CHECK (account_id = app_current_account() OR account_id IS NULL);

CREATE POLICY platform_escape ON audit_log
    FOR ALL TO kommohub_migrator
    USING (true) WITH CHECK (true);

-- +goose Down

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOR t IN
        SELECT c.relname
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        JOIN pg_attribute a ON a.attrelid = c.oid
                           AND a.attname = 'account_id'
                           AND a.attnum > 0
                           AND NOT a.attisdropped
        WHERE n.nspname = 'public'
          AND c.relkind IN ('r', 'p')
        ORDER BY c.relname
    LOOP
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation ON public.%I', t);
        EXECUTE format('DROP POLICY IF EXISTS platform_escape  ON public.%I', t);
        EXECUTE format('ALTER TABLE public.%I DISABLE ROW LEVEL SECURITY', t);
    END LOOP;
END
$$;
-- +goose StatementEnd

ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE SELECT, INSERT, UPDATE, DELETE ON TABLES FROM kommohub_app, kommohub_migrator;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE USAGE, SELECT ON SEQUENCES FROM kommohub_app, kommohub_migrator;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_app') THEN
        EXECUTE 'DROP OWNED BY kommohub_app';
        EXECUTE 'DROP ROLE kommohub_app';
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_migrator') THEN
        EXECUTE 'DROP OWNED BY kommohub_migrator';
        EXECUTE 'DROP ROLE kommohub_migrator';
    END IF;
END
$$;
-- +goose StatementEnd

DROP FUNCTION IF EXISTS app_current_user();
DROP FUNCTION IF EXISTS app_current_account();
