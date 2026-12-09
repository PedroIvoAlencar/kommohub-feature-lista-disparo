--
-- Schema REAL de produção (fonte do sqlc — ver sqlc.yaml).
--
-- Extraído com pg_dump --schema-only --no-owner --no-privileges do RDS
-- (PostgreSQL 18.3) em 21/09/2026, após o DDL 004 (resposta em áudio).
-- Meta-comandos \restrict e SET transaction_timeout (PG17+) removidos para o
-- arquivo carregar em Postgres 16 (CI e dev).
--
-- Para reextrair: make prod-schema (ou a task Fargate kommohub-inspecao-schema).
--

--
-- PostgreSQL database dump
--
-- Dumped from database version 18.3
-- Dumped by pg_dump version 18.6
SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;
--
-- Name: pgcrypto; Type: EXTENSION; Schema: -; Owner: -
--
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;
--
-- Name: EXTENSION pgcrypto; Type: COMMENT; Schema: -; Owner: -
--
COMMENT ON EXTENSION pgcrypto IS 'cryptographic functions';
SET default_tablespace = '';
SET default_table_access_method = heap;
--
-- Name: account_members; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.account_members (
    account_id uuid NOT NULL,
    user_id uuid NOT NULL,
    role text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT account_members_role_check CHECK ((role = ANY (ARRAY['admin'::text, 'operator'::text, 'viewer'::text])))
);
--
-- Name: accounts; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.accounts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    subdomain text NOT NULL,
    cor text DEFAULT '#4F46E5'::text NOT NULL,
    ini text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    retention_days integer,
    audit_guidelines text DEFAULT ''::text NOT NULL,
    org_id uuid
);
--
-- Name: agent_actions; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.agent_actions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    tool text NOT NULL,
    input jsonb DEFAULT '{}'::jsonb NOT NULL,
    before_val text DEFAULT ''::text NOT NULL,
    after_val text DEFAULT ''::text NOT NULL,
    result text DEFAULT ''::text NOT NULL,
    cost_tokens integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: agent_prompt_versions; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.agent_prompt_versions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    version text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    body text NOT NULL,
    author text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: agent_turn_claims; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.agent_turn_claims (
    conversation_id uuid NOT NULL,
    inbound_message_id uuid NOT NULL,
    claimed_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: ai_agents; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.ai_agents (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    model text DEFAULT 'gpt-4o-mini'::text NOT NULL,
    temperature real DEFAULT 0.7 NOT NULL,
    system_prompt text DEFAULT ''::text NOT NULL,
    debounce_seconds integer DEFAULT 12 NOT NULL,
    business_start text DEFAULT '08:00'::text NOT NULL,
    business_end text DEFAULT '19:00'::text NOT NULL,
    timezone text DEFAULT 'America/Sao_Paulo'::text NOT NULL,
    max_tool_calls integer DEFAULT 4 NOT NULL,
    opt_out_words text[] DEFAULT ARRAY['parar'::text, 'sair'::text, 'cancelar'::text] NOT NULL,
    active boolean DEFAULT true NOT NULL,
    current_version text DEFAULT 'v1'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    tools jsonb DEFAULT '[]'::jsonb NOT NULL,
    allowed_stages uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    mcp_consulta_obrigatoria boolean DEFAULT true NOT NULL,
    responder_com_audio boolean DEFAULT false NOT NULL,
    voz_elevenlabs text DEFAULT ''::text NOT NULL,
    responder_fora_do_horario boolean DEFAULT false NOT NULL,
    ritmo_resposta text DEFAULT 'instantaneo'::text NOT NULL,
    max_tokens_resposta integer DEFAULT 0 NOT NULL,
    ignorar_fala_automatica boolean DEFAULT false NOT NULL
);
--
-- Name: assignment_config; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.assignment_config (
    account_id uuid NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    on_create boolean DEFAULT true NOT NULL,
    on_handoff boolean DEFAULT true NOT NULL,
    last_assignee_user_id uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    membros_do_rodizio uuid[]
);
--
-- Name: audit_log; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.audit_log (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid,
    user_id uuid,
    action text NOT NULL,
    target text DEFAULT ''::text NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: automation_dispatches; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.automation_dispatches (
    account_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    rule_id uuid,
    kind text DEFAULT 'regra'::text NOT NULL,
    message_sent boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: automation_rules; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.automation_rules (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    name text NOT NULL,
    trigger_type text NOT NULL,
    trigger_desc text DEFAULT ''::text NOT NULL,
    conditions jsonb DEFAULT '[]'::jsonb NOT NULL,
    actions jsonb DEFAULT '[]'::jsonb NOT NULL,
    active boolean DEFAULT true NOT NULL,
    exec_count integer DEFAULT 0 NOT NULL,
    sort integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: automation_runs; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.automation_runs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    rule_id uuid NOT NULL,
    lead_label text DEFAULT ''::text NOT NULL,
    result text DEFAULT ''::text NOT NULL,
    ok boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: blueprints; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.blueprints (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid,
    slug text NOT NULL,
    name text NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    body jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: conversation_instances; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.conversation_instances (
    conversation_id uuid NOT NULL,
    instance_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: conversations; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.conversations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    external_lead_id bigint,
    chat_id text DEFAULT ''::text NOT NULL,
    name text NOT NULL,
    phone text DEFAULT ''::text NOT NULL,
    funnel text DEFAULT ''::text NOT NULL,
    stage text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'ia'::text NOT NULL,
    paused boolean DEFAULT false NOT NULL,
    human boolean DEFAULT false NOT NULL,
    unread integer DEFAULT 0 NOT NULL,
    cost_tokens integer DEFAULT 0 NOT NULL,
    last_message_at timestamp with time zone DEFAULT now() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    assignee_user_id uuid,
    email text DEFAULT ''::text NOT NULL,
    contato_autorizado_em timestamp with time zone,
    contato_autorizado_origem text DEFAULT ''::text NOT NULL,
    optout_em timestamp with time zone,
    canal text DEFAULT 'whatsapp'::text NOT NULL,
    instagram_conta_id uuid,
    instagram_usuario_id text DEFAULT ''::text NOT NULL,
    instagram_usuario text DEFAULT ''::text NOT NULL,
    instagram_foto text DEFAULT ''::text NOT NULL,
    instagram_perfil_em timestamp with time zone,
    anuncio_id text DEFAULT ''::text NOT NULL,
    anuncio_titulo text DEFAULT ''::text NOT NULL,
    integracao_conta_id uuid,
    integracao_usuario_id text DEFAULT ''::text NOT NULL,
    integracao_usuario text DEFAULT ''::text NOT NULL,
    valor_centavos bigint,
    CONSTRAINT conversations_contato_autorizado_origem_check CHECK ((contato_autorizado_origem = ANY (ARRAY[''::text, 'planilha'::text, 'cadastro'::text]))),
    CONSTRAINT conversations_canal_check CHECK ((canal = ANY (ARRAY['whatsapp'::text, 'instagram'::text, 'mercadolivre'::text, 'olx'::text])))
);
--
-- Name: credentials; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.credentials (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    kind text NOT NULL,
    secret_ref text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT credentials_kind_check CHECK ((kind = ANY (ARRAY['kommo_token'::text, 'uazapi_instance'::text, 'openai_key'::text, 'uazapi_url'::text, 'uazapi_token'::text, 'mcp_produtos_url'::text, 'mcp_produtos_token'::text, 'elevenlabs_key'::text, 'deepseek_key'::text, 'instagram_app_id'::text, 'instagram_app_secret'::text, 'meta_app_secret'::text, 'instagram_verify_token'::text, 'hermes_key'::text])))
);
--
-- Name: custom_field_values; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.custom_field_values (
    account_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    field_id uuid NOT NULL,
    value text DEFAULT ''::text NOT NULL,
    filled_by text DEFAULT 'ai'::text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT custom_field_values_filled_by_check CHECK ((filled_by = ANY (ARRAY['ai'::text, 'human'::text, 'import'::text])))
);
--
-- Name: custom_fields; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.custom_fields (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    external_id bigint,
    entity text NOT NULL,
    name text NOT NULL,
    field_type text NOT NULL,
    required boolean DEFAULT false NOT NULL,
    ai_fill_enabled boolean DEFAULT false NOT NULL,
    ai_fill_instruction text DEFAULT ''::text NOT NULL,
    sort integer DEFAULT 0 NOT NULL,
    sync_state text DEFAULT 'local'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    enums jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT custom_fields_entity_check CHECK ((entity = ANY (ARRAY['lead'::text, 'contact'::text, 'company'::text]))),
    CONSTRAINT custom_fields_sync_state_check CHECK ((sync_state = ANY (ARRAY['synced'::text, 'pending'::text, 'local'::text])))
);
--
-- Name: digest_config; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.digest_config (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    hour text DEFAULT '19:00'::text NOT NULL,
    sender_account_id uuid,
    last_run_at timestamp with time zone,
    last_report text DEFAULT ''::text NOT NULL,
    account_id uuid NOT NULL,
    report_sections text DEFAULT ''::text NOT NULL,
    report_instruction text DEFAULT ''::text NOT NULL
);
--
-- Name: digest_recipients; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.digest_recipients (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    phone text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    account_id uuid NOT NULL
);
--
-- Name: followup_cadences; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.followup_cadences (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    active boolean DEFAULT true NOT NULL,
    stop_on_reply boolean DEFAULT true NOT NULL,
    stop_on_stage boolean DEFAULT true NOT NULL,
    stop_on_optout boolean DEFAULT true NOT NULL,
    business_hours_only boolean DEFAULT true NOT NULL,
    sent_count integer DEFAULT 0 NOT NULL,
    optout_count integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    replied_count integer DEFAULT 0 NOT NULL
);
--
-- Name: followup_enrollments; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.followup_enrollments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    cadence_id uuid NOT NULL,
    conversation_id uuid,
    lead_label text DEFAULT ''::text NOT NULL,
    next_step integer DEFAULT 0 NOT NULL,
    next_run_at timestamp with time zone DEFAULT now() NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    stop_reason text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    start_stage text DEFAULT ''::text NOT NULL
);
--
-- Name: followup_steps; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.followup_steps (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    cadence_id uuid NOT NULL,
    sort integer DEFAULT 0 NOT NULL,
    wait_label text DEFAULT ''::text NOT NULL,
    wait_minutes integer DEFAULT 0 NOT NULL,
    message_template text DEFAULT ''::text NOT NULL
);
--
-- Name: goose_db_version; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.goose_db_version (
    id integer NOT NULL,
    version_id bigint NOT NULL,
    is_applied boolean NOT NULL,
    tstamp timestamp without time zone DEFAULT now() NOT NULL
);
--
-- Name: goose_db_version_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--
ALTER TABLE public.goose_db_version ALTER COLUMN id ADD GENERATED BY DEFAULT AS IDENTITY (
    SEQUENCE NAME public.goose_db_version_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);
--
-- Name: messages; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.messages (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    direction text NOT NULL,
    author text NOT NULL,
    type text DEFAULT 'text'::text NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    media_url text DEFAULT ''::text NOT NULL,
    transcription text DEFAULT ''::text NOT NULL,
    external_id text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    media_key text DEFAULT ''::text NOT NULL,
    media_mime text DEFAULT ''::text NOT NULL,
    duration_seconds integer DEFAULT 0 NOT NULL,
    media_name text DEFAULT ''::text NOT NULL,
    idempotencia text DEFAULT ''::text NOT NULL,
    thread_externo text DEFAULT ''::text NOT NULL,
    contexto jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT messages_direction_check CHECK ((direction = ANY (ARRAY['in'::text, 'out'::text])))
);
--
-- Name: notification_prefs; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.notification_prefs (
    account_id uuid NOT NULL,
    user_id uuid NOT NULL,
    event text NOT NULL,
    channel text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    CONSTRAINT notification_prefs_channel_check CHECK ((channel = ANY (ARRAY['in_app'::text, 'email'::text, 'whatsapp'::text])))
);
--
-- Name: notifications; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.notifications (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid,
    event text DEFAULT ''::text NOT NULL,
    category text DEFAULT 'sistema'::text NOT NULL,
    level text DEFAULT 'gray'::text NOT NULL,
    title text NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    read boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: orgs; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.orgs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    plan text DEFAULT 'trial'::text NOT NULL,
    trial_ends_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: pipeline_stages; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.pipeline_stages (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    pipeline_id uuid NOT NULL,
    external_id bigint,
    name text NOT NULL,
    color text DEFAULT '#94A3B8'::text NOT NULL,
    sort integer DEFAULT 0 NOT NULL,
    sync_state text DEFAULT 'local'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT pipeline_stages_sync_state_check CHECK ((sync_state = ANY (ARRAY['synced'::text, 'pending'::text, 'local'::text])))
);
--
-- Name: pipelines; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.pipelines (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    external_id bigint,
    name text NOT NULL,
    sort integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: products; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.products (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    media_type text DEFAULT 'image'::text NOT NULL,
    media_url text DEFAULT ''::text NOT NULL,
    media_key text DEFAULT ''::text NOT NULL,
    media_name text DEFAULT ''::text NOT NULL,
    caption text DEFAULT ''::text NOT NULL,
    file_name text DEFAULT ''::text NOT NULL,
    active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT products_media_type_check CHECK ((media_type = ANY (ARRAY['image'::text, 'video'::text, 'document'::text])))
);
--
-- Name: summaries; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.summaries (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    conversation_id uuid,
    lead_label text DEFAULT ''::text NOT NULL,
    intent text DEFAULT ''::text NOT NULL,
    data_collected text DEFAULT ''::text NOT NULL,
    objections text DEFAULT ''::text NOT NULL,
    next_steps text DEFAULT ''::text NOT NULL,
    sentiment text DEFAULT 'neu'::text NOT NULL,
    via text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    audit_status text DEFAULT ''::text NOT NULL,
    audit_notes text DEFAULT ''::text NOT NULL,
    CONSTRAINT summaries_sentiment_check CHECK ((sentiment = ANY (ARRAY['pos'::text, 'neu'::text, 'neg'::text])))
);
--
-- Name: sync_operations; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.sync_operations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    kind text NOT NULL,
    status text DEFAULT 'ok'::text NOT NULL,
    summary jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT sync_operations_kind_check CHECK ((kind = ANY (ARRAY['diff'::text, 'apply'::text])))
);
--
-- Name: tags; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.tags (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    external_id bigint,
    entity text NOT NULL,
    name text NOT NULL,
    sync_state text DEFAULT 'local'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tags_entity_check CHECK ((entity = ANY (ARRAY['lead'::text, 'contact'::text, 'company'::text]))),
    CONSTRAINT tags_sync_state_check CHECK ((sync_state = ANY (ARRAY['synced'::text, 'pending'::text, 'local'::text])))
);
--
-- Name: users; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    email text NOT NULL,
    name text NOT NULL,
    password_hash text NOT NULL,
    is_super_admin boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    org_id uuid
);
--
-- Name: webhook_events; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.webhook_events (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid,
    source text NOT NULL,
    external_id text NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    processed boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT webhook_events_source_check CHECK ((source = ANY (ARRAY['kommo'::text, 'uazapi'::text, 'noreply'::text, 'hook'::text, 'instagram'::text, 'integracao'::text])))
);
--
-- Name: whatsapp_instance_settings; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.whatsapp_instance_settings (
    instance_id uuid NOT NULL,
    ai_enabled boolean DEFAULT true NOT NULL,
    source_label text DEFAULT ''::text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
--
-- Name: whatsapp_instances; Type: TABLE; Schema: public; Owner: -
--
CREATE TABLE public.whatsapp_instances (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    name text NOT NULL,
    token_ref text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'disconnected'::text NOT NULL,
    phone text DEFAULT ''::text NOT NULL,
    connected_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT whatsapp_instances_status_check CHECK ((status = ANY (ARRAY['connected'::text, 'disconnected'::text, 'waiting'::text])))
);
--
-- Name: account_members account_members_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.account_members
    ADD CONSTRAINT account_members_pkey PRIMARY KEY (account_id, user_id);
--
-- Name: accounts accounts_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.accounts
    ADD CONSTRAINT accounts_pkey PRIMARY KEY (id);
--
-- Name: agent_actions agent_actions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.agent_actions
    ADD CONSTRAINT agent_actions_pkey PRIMARY KEY (id);
--
-- Name: agent_prompt_versions agent_prompt_versions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.agent_prompt_versions
    ADD CONSTRAINT agent_prompt_versions_pkey PRIMARY KEY (id);
--
-- Name: agent_turn_claims agent_turn_claims_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.agent_turn_claims
    ADD CONSTRAINT agent_turn_claims_pkey PRIMARY KEY (conversation_id, inbound_message_id);
--
-- Name: ai_agents ai_agents_account_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.ai_agents
    ADD CONSTRAINT ai_agents_account_id_key UNIQUE (account_id);
--
-- Name: ai_agents ai_agents_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.ai_agents
    ADD CONSTRAINT ai_agents_pkey PRIMARY KEY (id);
--
-- Name: assignment_config assignment_config_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.assignment_config
    ADD CONSTRAINT assignment_config_pkey PRIMARY KEY (account_id);
--
-- Name: audit_log audit_log_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.audit_log
    ADD CONSTRAINT audit_log_pkey PRIMARY KEY (id);
--
-- Name: automation_rules automation_rules_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.automation_rules
    ADD CONSTRAINT automation_rules_pkey PRIMARY KEY (id);
--
-- Name: automation_runs automation_runs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.automation_runs
    ADD CONSTRAINT automation_runs_pkey PRIMARY KEY (id);
--
-- Name: blueprints blueprints_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.blueprints
    ADD CONSTRAINT blueprints_pkey PRIMARY KEY (id);
--
-- Name: conversation_instances conversation_instances_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.conversation_instances
    ADD CONSTRAINT conversation_instances_pkey PRIMARY KEY (conversation_id);
--
-- Name: conversations conversations_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_pkey PRIMARY KEY (id);
--
-- Name: credentials credentials_account_id_kind_key; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.credentials
    ADD CONSTRAINT credentials_account_id_kind_key UNIQUE (account_id, kind);
--
-- Name: credentials credentials_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.credentials
    ADD CONSTRAINT credentials_pkey PRIMARY KEY (id);
--
-- Name: custom_field_values custom_field_values_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.custom_field_values
    ADD CONSTRAINT custom_field_values_pkey PRIMARY KEY (conversation_id, field_id);
--
-- Name: custom_fields custom_fields_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.custom_fields
    ADD CONSTRAINT custom_fields_pkey PRIMARY KEY (id);
--
-- Name: digest_config digest_config_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.digest_config
    ADD CONSTRAINT digest_config_pkey PRIMARY KEY (id);
--
-- Name: digest_recipients digest_recipients_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.digest_recipients
    ADD CONSTRAINT digest_recipients_pkey PRIMARY KEY (id);
--
-- Name: followup_cadences followup_cadences_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_cadences
    ADD CONSTRAINT followup_cadences_pkey PRIMARY KEY (id);
--
-- Name: followup_enrollments followup_enrollments_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_enrollments
    ADD CONSTRAINT followup_enrollments_pkey PRIMARY KEY (id);
--
-- Name: followup_steps followup_steps_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_steps
    ADD CONSTRAINT followup_steps_pkey PRIMARY KEY (id);
--
-- Name: goose_db_version goose_db_version_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.goose_db_version
    ADD CONSTRAINT goose_db_version_pkey PRIMARY KEY (id);
--
-- Name: messages messages_external_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_external_id_key UNIQUE (external_id);
--
-- Name: messages messages_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_pkey PRIMARY KEY (id);
--
-- Name: notification_prefs notification_prefs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.notification_prefs
    ADD CONSTRAINT notification_prefs_pkey PRIMARY KEY (account_id, user_id, event, channel);
--
-- Name: notifications notifications_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.notifications
    ADD CONSTRAINT notifications_pkey PRIMARY KEY (id);
--
-- Name: orgs orgs_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.orgs
    ADD CONSTRAINT orgs_pkey PRIMARY KEY (id);
--
-- Name: pipeline_stages pipeline_stages_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.pipeline_stages
    ADD CONSTRAINT pipeline_stages_pkey PRIMARY KEY (id);
--
-- Name: pipelines pipelines_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.pipelines
    ADD CONSTRAINT pipelines_pkey PRIMARY KEY (id);
--
-- Name: products products_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.products
    ADD CONSTRAINT products_pkey PRIMARY KEY (id);
--
-- Name: summaries summaries_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.summaries
    ADD CONSTRAINT summaries_pkey PRIMARY KEY (id);
--
-- Name: sync_operations sync_operations_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.sync_operations
    ADD CONSTRAINT sync_operations_pkey PRIMARY KEY (id);
--
-- Name: tags tags_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.tags
    ADD CONSTRAINT tags_pkey PRIMARY KEY (id);
--
-- Name: users users_email_key; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_email_key UNIQUE (email);
--
-- Name: users users_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);
--
-- Name: webhook_events webhook_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.webhook_events
    ADD CONSTRAINT webhook_events_pkey PRIMARY KEY (id);
--
-- Name: webhook_events webhook_events_source_external_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.webhook_events
    ADD CONSTRAINT webhook_events_source_external_id_key UNIQUE (source, external_id);
--
-- Name: whatsapp_instance_settings whatsapp_instance_settings_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.whatsapp_instance_settings
    ADD CONSTRAINT whatsapp_instance_settings_pkey PRIMARY KEY (instance_id);
--
-- Name: whatsapp_instances whatsapp_instances_account_name_key; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.whatsapp_instances
    ADD CONSTRAINT whatsapp_instances_account_name_key UNIQUE (account_id, name);
--
-- Name: whatsapp_instances whatsapp_instances_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.whatsapp_instances
    ADD CONSTRAINT whatsapp_instances_pkey PRIMARY KEY (id);
--
-- Name: accounts_subdomain_uniq; Type: INDEX; Schema: public; Owner: -
--
CREATE UNIQUE INDEX accounts_subdomain_uniq ON public.accounts USING btree (subdomain) WHERE (subdomain <> ''::text);
--
-- Name: idx_account_members_user; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_account_members_user ON public.account_members USING btree (user_id);
--
-- Name: idx_accounts_org; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_accounts_org ON public.accounts USING btree (org_id);
--
-- Name: idx_agent_actions_conversation; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_agent_actions_conversation ON public.agent_actions USING btree (conversation_id, created_at);
--
-- Name: idx_agent_turn_claims_quando; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_agent_turn_claims_quando ON public.agent_turn_claims USING btree (claimed_at);
--
-- Name: idx_audit_log_account_created; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_audit_log_account_created ON public.audit_log USING btree (account_id, created_at DESC);
--
-- Name: idx_automation_dispatches_conv; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_automation_dispatches_conv ON public.automation_dispatches USING btree (conversation_id, created_at);
--
-- Name: idx_automation_dispatches_regra; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_automation_dispatches_regra ON public.automation_dispatches USING btree (rule_id, conversation_id, created_at);
--
-- Name: idx_automation_rules_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_automation_rules_account ON public.automation_rules USING btree (account_id, sort);
--
-- Name: idx_automation_runs_rule; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_automation_runs_rule ON public.automation_runs USING btree (rule_id, created_at DESC);
--
-- Name: idx_cfv_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_cfv_account ON public.custom_field_values USING btree (account_id);
--
-- Name: idx_conversation_instances_instance; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_conversation_instances_instance ON public.conversation_instances USING btree (instance_id);
--
-- Name: idx_conversations_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_conversations_account ON public.conversations USING btree (account_id, last_message_at DESC);
--
-- Name: idx_conversations_assignee; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_conversations_assignee ON public.conversations USING btree (account_id, assignee_user_id);
--
-- Name: idx_conversations_account_phone; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_conversations_account_phone ON public.conversations USING btree (account_id, phone);
--
-- Name: idx_digest_config_account; Type: INDEX; Schema: public; Owner: -
--
CREATE UNIQUE INDEX idx_digest_config_account ON public.digest_config USING btree (account_id);
--
-- Name: idx_digest_recipients_account_phone; Type: INDEX; Schema: public; Owner: -
--
CREATE UNIQUE INDEX idx_digest_recipients_account_phone ON public.digest_recipients USING btree (account_id, phone);
--
-- Name: idx_fields_account_entity; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_fields_account_entity ON public.custom_fields USING btree (account_id, entity);
--
-- Name: idx_followup_enrollments_due; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_followup_enrollments_due ON public.followup_enrollments USING btree (account_id, status, next_run_at);
--
-- Name: idx_followup_steps_cadence; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_followup_steps_cadence ON public.followup_steps USING btree (cadence_id, sort);
--
-- Name: idx_messages_conversation; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_messages_conversation ON public.messages USING btree (conversation_id, created_at);
--
-- Name: idx_notifications_account_created; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_notifications_account_created ON public.notifications USING btree (account_id, created_at DESC);
--
-- Name: idx_pipelines_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_pipelines_account ON public.pipelines USING btree (account_id);
--
-- Name: idx_prompt_versions_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_prompt_versions_account ON public.agent_prompt_versions USING btree (account_id, created_at DESC);
--
-- Name: idx_stages_account_pipeline; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_stages_account_pipeline ON public.pipeline_stages USING btree (account_id, pipeline_id, sort);
--
-- Name: idx_summaries_account_created; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_summaries_account_created ON public.summaries USING btree (account_id, created_at DESC);
--
-- Name: idx_sync_ops_account_created; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_sync_ops_account_created ON public.sync_operations USING btree (account_id, created_at DESC);
--
-- Name: idx_tags_account_entity; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_tags_account_entity ON public.tags USING btree (account_id, entity);
--
-- Name: idx_users_org; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_users_org ON public.users USING btree (org_id);
--
-- Name: products_account_idx; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX products_account_idx ON public.products USING btree (account_id, active, name);
--
-- Name: account_members account_members_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.account_members
    ADD CONSTRAINT account_members_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: account_members account_members_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.account_members
    ADD CONSTRAINT account_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;
--
-- Name: agent_actions agent_actions_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.agent_actions
    ADD CONSTRAINT agent_actions_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: agent_actions agent_actions_conversation_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.agent_actions
    ADD CONSTRAINT agent_actions_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE;
--
-- Name: agent_prompt_versions agent_prompt_versions_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.agent_prompt_versions
    ADD CONSTRAINT agent_prompt_versions_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: ai_agents ai_agents_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.ai_agents
    ADD CONSTRAINT ai_agents_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: assignment_config assignment_config_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.assignment_config
    ADD CONSTRAINT assignment_config_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: audit_log audit_log_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.audit_log
    ADD CONSTRAINT audit_log_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE SET NULL;
--
-- Name: audit_log audit_log_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.audit_log
    ADD CONSTRAINT audit_log_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE SET NULL;
--
-- Name: automation_rules automation_rules_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.automation_rules
    ADD CONSTRAINT automation_rules_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: automation_runs automation_runs_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.automation_runs
    ADD CONSTRAINT automation_runs_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: automation_runs automation_runs_rule_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.automation_runs
    ADD CONSTRAINT automation_runs_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES public.automation_rules(id) ON DELETE CASCADE;
--
-- Name: blueprints blueprints_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.blueprints
    ADD CONSTRAINT blueprints_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: conversation_instances conversation_instances_conversation_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.conversation_instances
    ADD CONSTRAINT conversation_instances_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE;
--
-- Name: conversation_instances conversation_instances_instance_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.conversation_instances
    ADD CONSTRAINT conversation_instances_instance_id_fkey FOREIGN KEY (instance_id) REFERENCES public.whatsapp_instances(id) ON DELETE CASCADE;
--
-- Name: conversations conversations_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: credentials credentials_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.credentials
    ADD CONSTRAINT credentials_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: custom_field_values custom_field_values_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.custom_field_values
    ADD CONSTRAINT custom_field_values_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: custom_field_values custom_field_values_conversation_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.custom_field_values
    ADD CONSTRAINT custom_field_values_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE;
--
-- Name: custom_field_values custom_field_values_field_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.custom_field_values
    ADD CONSTRAINT custom_field_values_field_id_fkey FOREIGN KEY (field_id) REFERENCES public.custom_fields(id) ON DELETE CASCADE;
--
-- Name: custom_fields custom_fields_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.custom_fields
    ADD CONSTRAINT custom_fields_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: digest_config digest_config_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.digest_config
    ADD CONSTRAINT digest_config_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: digest_config digest_config_sender_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.digest_config
    ADD CONSTRAINT digest_config_sender_account_id_fkey FOREIGN KEY (sender_account_id) REFERENCES public.accounts(id) ON DELETE SET NULL;
--
-- Name: digest_recipients digest_recipients_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.digest_recipients
    ADD CONSTRAINT digest_recipients_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: followup_cadences followup_cadences_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_cadences
    ADD CONSTRAINT followup_cadences_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: followup_enrollments followup_enrollments_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_enrollments
    ADD CONSTRAINT followup_enrollments_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: followup_enrollments followup_enrollments_cadence_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_enrollments
    ADD CONSTRAINT followup_enrollments_cadence_id_fkey FOREIGN KEY (cadence_id) REFERENCES public.followup_cadences(id) ON DELETE CASCADE;
--
-- Name: followup_steps followup_steps_cadence_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.followup_steps
    ADD CONSTRAINT followup_steps_cadence_id_fkey FOREIGN KEY (cadence_id) REFERENCES public.followup_cadences(id) ON DELETE CASCADE;
--
-- Name: messages messages_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: messages messages_conversation_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE;
--
-- Name: notification_prefs notification_prefs_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.notification_prefs
    ADD CONSTRAINT notification_prefs_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: notification_prefs notification_prefs_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.notification_prefs
    ADD CONSTRAINT notification_prefs_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;
--
-- Name: notifications notifications_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.notifications
    ADD CONSTRAINT notifications_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: pipeline_stages pipeline_stages_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.pipeline_stages
    ADD CONSTRAINT pipeline_stages_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: pipeline_stages pipeline_stages_pipeline_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.pipeline_stages
    ADD CONSTRAINT pipeline_stages_pipeline_id_fkey FOREIGN KEY (pipeline_id) REFERENCES public.pipelines(id) ON DELETE CASCADE;
--
-- Name: pipelines pipelines_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.pipelines
    ADD CONSTRAINT pipelines_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: products products_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.products
    ADD CONSTRAINT products_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: summaries summaries_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.summaries
    ADD CONSTRAINT summaries_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: summaries summaries_conversation_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.summaries
    ADD CONSTRAINT summaries_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE SET NULL;
--
-- Name: sync_operations sync_operations_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.sync_operations
    ADD CONSTRAINT sync_operations_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: tags tags_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.tags
    ADD CONSTRAINT tags_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: webhook_events webhook_events_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.webhook_events
    ADD CONSTRAINT webhook_events_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Name: whatsapp_instances whatsapp_instances_account_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.whatsapp_instances
    ADD CONSTRAINT whatsapp_instances_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
--
-- Importação de leads por planilha (migration 015).
--
CREATE TABLE public.lead_imports (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    created_by uuid,
    file_name text DEFAULT ''::text NOT NULL,
    file_sha256 text DEFAULT ''::text NOT NULL,
    file_content bytea DEFAULT '\x'::bytea NOT NULL,
    encoding text DEFAULT 'utf-8'::text NOT NULL,
    delimiter text DEFAULT ','::text NOT NULL,
    header_row integer DEFAULT 1 NOT NULL,
    columns jsonb DEFAULT '[]'::jsonb NOT NULL,
    warnings jsonb DEFAULT '[]'::jsonb NOT NULL,
    mapping jsonb DEFAULT '[]'::jsonb NOT NULL,
    options jsonb DEFAULT '{}'::jsonb NOT NULL,
    plan_hash text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'draft'::text NOT NULL,
    total_rows integer DEFAULT 0 NOT NULL,
    processed integer DEFAULT 0 NOT NULL,
    created integer DEFAULT 0 NOT NULL,
    updated integer DEFAULT 0 NOT NULL,
    skipped integer DEFAULT 0 NOT NULL,
    failed integer DEFAULT 0 NOT NULL,
    lease_until timestamp with time zone,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT lead_imports_pkey PRIMARY KEY (id),
    CONSTRAINT lead_imports_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT lead_imports_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL,
    CONSTRAINT lead_imports_status_check CHECK ((status = ANY (ARRAY['draft'::text, 'validated'::text, 'running'::text, 'done'::text, 'cancelled'::text, 'failed'::text, 'expired'::text])))
);

CREATE INDEX idx_lead_imports_account ON public.lead_imports USING btree (account_id, created_at DESC);
CREATE UNIQUE INDEX lead_imports_uma_em_execucao ON public.lead_imports USING btree (account_id) WHERE (status = 'running'::text);

CREATE TABLE public.lead_import_rows (
    import_id uuid NOT NULL,
    line_no integer NOT NULL,
    account_id uuid NOT NULL,
    cells jsonb DEFAULT '[]'::jsonb NOT NULL,
    phone text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    conversation_id uuid,
    problems jsonb DEFAULT '[]'::jsonb NOT NULL,
    applied jsonb DEFAULT '{}'::jsonb NOT NULL,
    processed_at timestamp with time zone,
    CONSTRAINT lead_import_rows_pkey PRIMARY KEY (import_id, line_no),
    CONSTRAINT lead_import_rows_import_id_fkey FOREIGN KEY (import_id) REFERENCES public.lead_imports(id) ON DELETE CASCADE,
    CONSTRAINT lead_import_rows_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT lead_import_rows_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE SET NULL,
    CONSTRAINT lead_import_rows_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'created'::text, 'updated'::text, 'skipped'::text, 'error'::text])))
);

CREATE INDEX idx_lead_import_rows_status ON public.lead_import_rows USING btree (import_id, status, line_no);
CREATE INDEX idx_lead_import_rows_conversation ON public.lead_import_rows USING btree (conversation_id);

CREATE TABLE public.imported_leads (
    conversation_id uuid NOT NULL,
    account_id uuid NOT NULL,
    import_id uuid,
    line_no integer,
    first_contact_at timestamp with time zone,
    card_status text DEFAULT 'pending'::text NOT NULL,
    card_attempts integer DEFAULT 0 NOT NULL,
    card_error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    origin text DEFAULT 'import'::text NOT NULL,
    CONSTRAINT imported_leads_pkey PRIMARY KEY (conversation_id),
    CONSTRAINT imported_leads_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE,
    CONSTRAINT imported_leads_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT imported_leads_import_id_fkey FOREIGN KEY (import_id) REFERENCES public.lead_imports(id) ON DELETE SET NULL,
    CONSTRAINT imported_leads_card_status_check CHECK ((card_status = ANY (ARRAY['pending'::text, 'done'::text, 'no_kommo'::text, 'failed'::text]))),
    CONSTRAINT imported_leads_origin_check CHECK ((origin = ANY (ARRAY['import'::text, 'manual'::text])))
);

CREATE INDEX idx_imported_leads_aguardando ON public.imported_leads USING btree (account_id) WHERE (first_contact_at IS NULL);
CREATE TABLE public.envios_automaticos (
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

CREATE INDEX idx_envios_automaticos_fila ON public.envios_automaticos USING btree (account_id, numero, prioridade, criado_em) WHERE (status = 'fila'::text);
CREATE INDEX idx_envios_automaticos_enviados ON public.envios_automaticos USING btree (account_id, numero, enviado_em) WHERE (status = 'enviado'::text);
CREATE INDEX idx_envios_automaticos_enviando ON public.envios_automaticos USING btree (lease_ate) WHERE (status = 'enviando'::text);

CREATE TABLE public.ritmo_dos_numeros (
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

CREATE TABLE public.instagram_contas (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    ig_user_id text NOT NULL,
    usuario text DEFAULT ''::text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    token_ref text DEFAULT ''::text NOT NULL,
    token_expira_em timestamp with time zone,
    token_renovado_em timestamp with time zone,
    status text DEFAULT 'conectada'::text NOT NULL,
    ia_ativa boolean DEFAULT true NOT NULL,
    fonte text DEFAULT 'Instagram'::text NOT NULL,
    aviso_automatico text DEFAULT 'Aqui é o assistente virtual da {{empresa}}. Se preferir falar com uma pessoa, é só pedir.'::text NOT NULL,
    conectada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT instagram_contas_pkey PRIMARY KEY (id),
    CONSTRAINT instagram_contas_account_id_ig_user_id_key UNIQUE (account_id, ig_user_id),
    CONSTRAINT instagram_contas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT instagram_contas_status_check CHECK ((status = ANY (ARRAY['conectada'::text, 'expirada'::text, 'desconectada'::text])))
);

-- A FK fica depois da tabela: conversations é criada antes de instagram_contas.
ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_instagram_conta_id_fkey FOREIGN KEY (instagram_conta_id) REFERENCES public.instagram_contas(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX idx_conversations_instagram_usuario ON public.conversations USING btree (instagram_conta_id, instagram_usuario_id) WHERE (canal = 'instagram'::text);

-- Chaves de API por conta (migration 021).
CREATE TABLE public.chaves_api (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    nome text NOT NULL,
    papel text NOT NULL,
    hash bytea NOT NULL,
    dica text NOT NULL,
    criada_por uuid NOT NULL,
    criada_em timestamp with time zone DEFAULT now() NOT NULL,
    ultimo_uso_em timestamp with time zone,
    revogada_em timestamp with time zone,
    CONSTRAINT chaves_api_pkey PRIMARY KEY (id),
    CONSTRAINT chaves_api_hash_key UNIQUE (hash),
    CONSTRAINT chaves_api_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT chaves_api_criada_por_fkey FOREIGN KEY (criada_por) REFERENCES public.users(id) ON DELETE CASCADE,
    CONSTRAINT chaves_api_papel_check CHECK ((papel = ANY (ARRAY['operator'::text, 'viewer'::text])))
);
CREATE INDEX idx_chaves_api_ativas ON public.chaves_api USING btree (account_id) WHERE (revogada_em IS NULL);


-- Integrações (migration 023).
CREATE TABLE public.integracoes_ativas (
    account_id uuid NOT NULL,
    integracao text NOT NULL,
    ativada_em timestamp with time zone DEFAULT now() NOT NULL,
    ativada_por uuid,
    CONSTRAINT integracoes_ativas_pkey PRIMARY KEY (account_id, integracao),
    CONSTRAINT integracoes_ativas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT integracoes_ativas_ativada_por_fkey FOREIGN KEY (ativada_por) REFERENCES public.users(id) ON DELETE SET NULL,
    CONSTRAINT integracoes_ativas_integracao_check CHECK ((integracao = ANY (ARRAY['mercadolivre'::text, 'olx'::text, 'hermes'::text, 'maquinadevendas'::text])))
);

CREATE TABLE public.integracao_contas (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    integracao text NOT NULL,
    externo_id text NOT NULL,
    usuario text DEFAULT ''::text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'conectada'::text NOT NULL,
    motivo_status text DEFAULT ''::text NOT NULL,
    ia_ativa boolean DEFAULT false NOT NULL,
    ia_em_publico boolean DEFAULT false NOT NULL,
    fonte text DEFAULT ''::text NOT NULL,
    lead_por_pedido boolean DEFAULT false NOT NULL,
    etapa_do_pedido uuid,
    catalogo boolean DEFAULT false NOT NULL,
    conectada_em timestamp with time zone DEFAULT now() NOT NULL,
    atualizada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT integracao_contas_pkey PRIMARY KEY (id),
    CONSTRAINT integracao_contas_account_id_integracao_externo_id_key UNIQUE (account_id, integracao, externo_id),
    CONSTRAINT integracao_contas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT integracao_contas_etapa_do_pedido_fkey FOREIGN KEY (etapa_do_pedido) REFERENCES public.pipeline_stages(id) ON DELETE SET NULL,
    CONSTRAINT integracao_contas_integracao_check CHECK ((integracao = ANY (ARRAY['mercadolivre'::text, 'olx'::text]))),
    CONSTRAINT integracao_contas_status_check CHECK ((status = ANY (ARRAY['conectada'::text, 'expirada'::text, 'desconectada'::text])))
);

-- Canal de integração nas conversas (migration 025). A FK fica depois da
-- tabela: conversations é criada antes de integracao_contas.
ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_integracao_conta_id_fkey FOREIGN KEY (integracao_conta_id) REFERENCES public.integracao_contas(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX idx_conversations_integracao_usuario ON public.conversations USING btree (integracao_conta_id, integracao_usuario_id) WHERE (integracao_conta_id IS NOT NULL);

CREATE TABLE public.integracao_threads (
    conversation_id uuid NOT NULL,
    account_id uuid NOT NULL,
    tipo text NOT NULL,
    externo text NOT NULL,
    status text DEFAULT 'aberta'::text NOT NULL,
    motivo text DEFAULT ''::text NOT NULL,
    contexto jsonb DEFAULT '{}'::jsonb NOT NULL,
    ultima_entrada_em timestamp with time zone,
    ultima_saida_em timestamp with time zone,
    respondida_em timestamp with time zone,
    criada_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT integracao_threads_pkey PRIMARY KEY (conversation_id, tipo, externo),
    CONSTRAINT integracao_threads_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE,
    CONSTRAINT integracao_threads_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT integracao_threads_status_check CHECK ((status = ANY (ARRAY['aberta'::text, 'respondida'::text, 'encerrada'::text, 'bloqueada'::text])))
);
CREATE INDEX idx_integracao_threads_abertas ON public.integracao_threads USING btree (conversation_id, criada_em) WHERE (status = 'aberta'::text);

-- 029: histórico de etapa. O trigger vem com a função idêntica à da migration:
-- o teste do migrador compara as duas.
CREATE TABLE public.movimentos_de_etapa (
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
CREATE INDEX idx_movimentos_de_etapa_conta ON public.movimentos_de_etapa USING btree (account_id, em);
CREATE INDEX idx_movimentos_de_etapa_conversa ON public.movimentos_de_etapa USING btree (conversation_id, em);

CREATE FUNCTION public.registrar_movimento_de_etapa() RETURNS trigger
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

CREATE TRIGGER movimento_ao_entrar_no_funil AFTER INSERT ON public.conversations
    FOR EACH ROW WHEN (((new.funnel <> ''::text) OR (new.stage <> ''::text)))
    EXECUTE FUNCTION public.registrar_movimento_de_etapa();
CREATE TRIGGER movimento_ao_mudar_de_etapa AFTER UPDATE OF funnel, stage ON public.conversations
    FOR EACH ROW WHEN (((old.funnel IS DISTINCT FROM new.funnel) OR (old.stage IS DISTINCT FROM new.stage)))
    EXECUTE FUNCTION public.registrar_movimento_de_etapa();

--
-- Máquina de Vendas (migration 030): o papel de cada etapa no funil e o índice
-- do painel. O valor do negócio é a coluna conversations.valor_centavos.
--

CREATE TABLE public.maquina_etapas (
    account_id uuid NOT NULL,
    stage_id uuid NOT NULL,
    papel text NOT NULL,
    sugerido boolean DEFAULT false NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT maquina_etapas_pkey PRIMARY KEY (account_id, stage_id),
    CONSTRAINT maquina_etapas_account_id_fkey FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT maquina_etapas_stage_id_fkey FOREIGN KEY (stage_id) REFERENCES public.pipeline_stages(id) ON DELETE CASCADE,
    CONSTRAINT maquina_etapas_papel_check CHECK ((papel = ANY (ARRAY['novo'::text, 'em_conversa'::text, 'qualificado'::text, 'proposta'::text, 'ganho'::text, 'perdido'::text, 'ignorar'::text])))
);

CREATE INDEX idx_conversations_conta_criacao ON public.conversations USING btree (account_id, created_at);

--
-- Lista de disparo (migration 0NN). Ver o comentário da migration: a lista é
-- o CADASTRO do que se pretende disparar, com dois estados independentes
-- (verificado e disparado), separada da fila de execução
-- (envios_automaticos) de propósito.
--
CREATE TABLE public.lista_de_disparo (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    numero text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    instagram text DEFAULT ''::text NOT NULL,
    verificado boolean DEFAULT false NOT NULL,
    verificado_em timestamp with time zone,
    disparado boolean DEFAULT false NOT NULL,
    disparado_em timestamp with time zone,
    observacao text DEFAULT ''::text NOT NULL,
    criado_por uuid,
    criado_em timestamp with time zone DEFAULT now() NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY public.lista_de_disparo
    ADD CONSTRAINT lista_de_disparo_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.lista_de_disparo
    ADD CONSTRAINT lista_de_disparo_account_id_fkey
        FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE;
ALTER TABLE ONLY public.lista_de_disparo
    ADD CONSTRAINT lista_de_disparo_criado_por_fkey
        FOREIGN KEY (criado_por) REFERENCES public.users(id) ON DELETE SET NULL;
ALTER TABLE ONLY public.lista_de_disparo
    ADD CONSTRAINT lista_de_disparo_numero_unico UNIQUE (account_id, numero);
CREATE INDEX idx_lista_de_disparo_conta
    ON public.lista_de_disparo USING btree (account_id, disparado, verificado, atualizado_em DESC);
--
-- PostgreSQL database dump complete
--

