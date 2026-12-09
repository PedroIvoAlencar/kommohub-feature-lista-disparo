-- KommoHub v2 — extensões, tipos enumerados e utilitários compartilhados.
--
-- Convenções adotadas por todo o schema:
--
--   * Toda chave primária é `uuid`. O DEFAULT é `gen_random_uuid()` (UUID v4, do
--     pgcrypto) apenas como rede de segurança: a aplicação Go gera **UUID v7**
--     e envia o id explicitamente no INSERT. UUID v7 é ordenável no tempo, o
--     que mantém a localidade dos índices B-tree em tabelas de alta escrita
--     (messages, automation_runs, outbox) e evita a fragmentação típica do v4.
--     Quando o Postgres passar a expor `uuidv7()` nativo, basta trocar o
--     DEFAULT — nenhuma coluna muda.
--
--   * `created_at timestamptz NOT NULL DEFAULT now()` em tudo que é registro de
--     fato; `updated_at timestamptz` só onde o registro é mutável, sempre com o
--     trigger `set_updated_at()` definido abaixo.
--
--   * Segredos de tenant (token Kommo, chave OpenAI, tokens uazapi, segredo
--     TOTP) são `bytea` com sufixo `_enc`: envelope encryption AES-256-GCM,
--     DEK protegida pelo KMS. Nunca `text`. O que a API devolve ao cliente é a
--     coluna `_hint` correspondente (ex.: os 4 últimos caracteres).
--
--   * Enums nativos do Postgres em vez de `text` + CHECK: o catálogo vira a
--     fonte da verdade, o sqlc gera tipos Go de verdade e o valor ocupa 4 bytes.
--     Todos os rótulos são **em inglês ou no identificador de domínio** — nunca
--     o rótulo traduzido que o v1 trafegava (lacuna 13).

-- +goose Up

-- pgcrypto  → gen_random_uuid(), digest(), gen_random_bytes()
-- pg_trgm   → busca por similaridade em nome/telefone no inbox
-- btree_gin → permite prefixar um índice GIN por account_id (multi-tenant)
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gin;
CREATE EXTENSION IF NOT EXISTS citext;

-- ---------------------------------------------------------------- tenancy

-- Plano comercial da organização (agência).
CREATE TYPE org_plan AS ENUM ('trial', 'starter', 'pro', 'enterprise');

-- Papel do usuário dentro de UMA conta (memberships). `is_super_admin` é uma
-- flag separada em `users`, ortogonal a este enum.
CREATE TYPE user_role AS ENUM ('admin', 'operator', 'viewer');

-- ---------------------------------------------------------------- contas

-- Wizard de conexão, dois caminhos: com CRM ou só WhatsApp.
CREATE TYPE account_mode AS ENUM ('kommo', 'solo');

-- Saúde da credencial do Kommo. `expired` existe separado de `error` porque é
-- o caso que o painel precisa distinguir para pedir um token novo (§10:
-- "detecta token expirado antes do cliente reclamar").
CREATE TYPE kommo_status AS ENUM ('not_configured', 'connected', 'expired', 'error');

-- Estado da instância de WhatsApp (uazapi hoje, Meta Cloud API amanhã).
CREATE TYPE whatsapp_status AS ENUM ('disconnected', 'waiting_qr', 'connected', 'error');

-- De onde sai a chave da OpenAI usada por esta conta.
CREATE TYPE openai_key_source AS ENUM ('account', 'global');

-- ---------------------------------------------------------------- espelho do Kommo

-- Estado de sincronização por entidade espelhada.
--   synced  → igual ao Kommo
--   pending → alterado aqui, ainda não empurrado (entra no sync/diff)
--   local   → só existe aqui, sem external_id
--   failed  → o último sync/apply devolveu esta entidade em `failed[]`
CREATE TYPE sync_state AS ENUM ('synced', 'pending', 'local', 'failed');

-- Entidade do Kommo à qual o campo/tag pertence.
CREATE TYPE field_entity AS ENUM ('lead', 'contact', 'company');

-- ⚑ Lacuna 13: no v1 o tipo trafegava como rótulo em português ("Data e hora")
-- e era regex-matched em outra tela. Aqui é enum, em inglês, e a tradução vive
-- exclusivamente no i18n do frontend.
CREATE TYPE field_type AS ENUM ('text', 'number', 'select', 'multiselect', 'date', 'datetime');

-- ---------------------------------------------------------------- conversas

-- Espelha os filtros do inbox (§2.6).
--   ai_active → a IA está no comando
--   human     → um operador assumiu (handoff concluído)
--   handoff   → a IA pediu escalada, ninguém assumiu ainda
--   no_reply  → aguardando resposta do lead há mais que o limiar
--   closed    → encerrada
CREATE TYPE conversation_status AS ENUM ('ai_active', 'human', 'handoff', 'no_reply', 'closed');

-- Quem produziu a mensagem. `system` são os eventos da thread (pausou a IA,
-- assumiu, mudou de etapa), renderizados como separador e não como bolha.
CREATE TYPE message_author AS ENUM ('lead', 'ai', 'human', 'system');

CREATE TYPE message_type AS ENUM (
    'text', 'image', 'audio', 'video', 'document', 'sticker', 'location', 'contact', 'system'
);

-- ---------------------------------------------------------------- automações

-- 7 gatilhos + `responder_lead`, que não dispara nada: é o filtro de quem a IA
-- atende (§2.7).
CREATE TYPE trigger_type AS ENUM (
    'mensagem_recebida',
    'mensagem_enviada',
    'lead_criado',
    'etapa_alterada',
    'sem_resposta',
    'agendado',
    'periodico',
    'responder_lead'
);

-- As 11 ações. Os identificadores são exatamente os que o v1 já usava no
-- payload, para o backfill não precisar de tradução.
CREATE TYPE action_type AS ENUM (
    'enviar_mensagem_template',
    'iniciar_cadencia',
    'parar_cadencia',
    'mover_card',
    'adicionar_tag',
    'remover_tag',
    'preencher_campo',
    'criar_tarefa',
    'concluir_tarefas',
    'notificar_admin',
    'toggle_agente',
    'chamar_webhook_externo',
    'reavaliar_ficha',
    'reavaliar_ficha_etapa'
);

CREATE TYPE condition_operator AS ENUM ('contains', 'eq', 'ne', 'gte', 'lte');

-- ---------------------------------------------------------------- cadências

CREATE TYPE enrollment_status AS ENUM ('active', 'stopped', 'done');

-- ---------------------------------------------------------------- inteligência

-- Resultado da auditoria do resumo contra as diretrizes da conta.
-- Conforme / Alerta / Violação — em inglês pelo mesmo motivo da lacuna 13.
CREATE TYPE audit_status AS ENUM ('compliant', 'warning', 'violation');

CREATE TYPE sentiment AS ENUM ('positive', 'neutral', 'negative');

-- ---------------------------------------------------------------- plataforma

CREATE TYPE notification_channel AS ENUM ('panel', 'email', 'whatsapp');

CREATE TYPE notification_level AS ENUM ('info', 'warning', 'critical');

-- Os 6 eventos da matriz de preferências (§2.10). `budget_exceeded` já existia
-- no v1 sem nenhum rastreio de custo por trás — a tabela `ai_usage` de
-- 00010 é o que finalmente o implementa (lacuna 8).
CREATE TYPE notification_event AS ENUM (
    'wa_disconnected',
    'sync_failure',
    'handoff',
    'hot_lead',
    'budget_exceeded',
    'daily_summary'
);

-- Filtro de categoria da central de notificações.
CREATE TYPE notification_category AS ENUM ('error', 'handoff', 'hot_lead', 'system');

-- ---------------------------------------------------------------- utilitários

-- Trigger genérico de `updated_at`. Só escreve se a linha realmente mudou, o
-- que evita bumpar o timestamp em UPDATEs idempotentes.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF row(NEW.*) IS DISTINCT FROM row(OLD.*) THEN
        NEW.updated_at := now();
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION set_updated_at() IS
    'Trigger BEFORE UPDATE: mantém updated_at. Aplicado em toda tabela mutável.';

-- +goose Down

DROP FUNCTION IF EXISTS set_updated_at();

DROP TYPE IF EXISTS notification_category;
DROP TYPE IF EXISTS notification_event;
DROP TYPE IF EXISTS notification_level;
DROP TYPE IF EXISTS notification_channel;
DROP TYPE IF EXISTS sentiment;
DROP TYPE IF EXISTS audit_status;
DROP TYPE IF EXISTS enrollment_status;
DROP TYPE IF EXISTS condition_operator;
DROP TYPE IF EXISTS action_type;
DROP TYPE IF EXISTS trigger_type;
DROP TYPE IF EXISTS message_type;
DROP TYPE IF EXISTS message_author;
DROP TYPE IF EXISTS conversation_status;
DROP TYPE IF EXISTS field_type;
DROP TYPE IF EXISTS field_entity;
DROP TYPE IF EXISTS sync_state;
DROP TYPE IF EXISTS openai_key_source;
DROP TYPE IF EXISTS whatsapp_status;
DROP TYPE IF EXISTS kommo_status;
DROP TYPE IF EXISTS account_mode;
DROP TYPE IF EXISTS user_role;
DROP TYPE IF EXISTS org_plan;

-- As extensões não são derrubadas: podem estar em uso por outros schemas do
-- mesmo banco e recriá-las é barato.
