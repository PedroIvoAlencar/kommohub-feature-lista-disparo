--
-- PostgreSQL database dump
--
\restrict w12zEu0uBUwDMgCLJbU48mwLsj7apTZ1sWmhXozZSiIx8SQvdd9RpmZ6piD9dvX
-- Dumped from database version 16.13
-- Dumped by pg_dump version 16.14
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
    audit_guidelines text DEFAULT ''::text NOT NULL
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
    tools jsonb DEFAULT '[]'::jsonb NOT NULL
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
    created_at timestamp with time zone DEFAULT now() NOT NULL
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
    CONSTRAINT credentials_kind_check CHECK ((kind = ANY (ARRAY['kommo_token'::text, 'uazapi_instance'::text, 'openai_key'::text, 'uazapi_url'::text, 'uazapi_token'::text])))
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
    updated_at timestamp with time zone DEFAULT now() NOT NULL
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
    CONSTRAINT webhook_events_source_check CHECK ((source = ANY (ARRAY['kommo'::text, 'uazapi'::text, 'noreply'::text, 'hook'::text])))
);
--
-- Name: whatsapp_instances; Type: TABLE; Schema: public; Owner: -
--
-- De qual número veio cada conversa. Tabela à parte, e não coluna em
-- conversations, porque a v1 continua lendo conversations no mesmo banco.
-- Ausência de linha é estado legítimo: conversa da época do número único.
-- Catálogo de produtos que o agente pode MOSTRAR ao lead. A mídia é referenciada
-- por URL e não hospedada aqui: o provedor busca o arquivo na hora do envio.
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

CREATE TABLE public.whatsapp_instance_settings (
    instance_id uuid NOT NULL,
    ai_enabled boolean DEFAULT true NOT NULL,
    source_label text DEFAULT ''::text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.agent_turn_claims (
    conversation_id uuid NOT NULL,
    inbound_message_id uuid NOT NULL,
    claimed_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.conversation_instances (
    conversation_id uuid NOT NULL,
    instance_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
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
-- Name: whatsapp_instances whatsapp_instances_account_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--
-- Unicidade por NOME, não por conta: uma conta tem vários números, e o que
-- não pode repetir é o apelido que distingue um do outro na tela.
-- Ver docs/ddl/001-multiplos-numeros.sql.
ALTER TABLE ONLY public.whatsapp_instances
    ADD CONSTRAINT whatsapp_instances_account_name_key UNIQUE (account_id, name);
--
-- Name: whatsapp_instances whatsapp_instances_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--
ALTER TABLE ONLY public.whatsapp_instances
    ADD CONSTRAINT whatsapp_instances_pkey PRIMARY KEY (id);
--
-- Name: conversation_instances conversation_instances_pkey; Type: CONSTRAINT
--
ALTER TABLE ONLY public.conversation_instances
    ADD CONSTRAINT conversation_instances_pkey PRIMARY KEY (conversation_id);

ALTER TABLE ONLY public.agent_turn_claims
    ADD CONSTRAINT agent_turn_claims_pkey PRIMARY KEY (conversation_id, inbound_message_id);

ALTER TABLE ONLY public.whatsapp_instance_settings
    ADD CONSTRAINT whatsapp_instance_settings_pkey PRIMARY KEY (instance_id);
ALTER TABLE ONLY public.conversation_instances
    ADD CONSTRAINT conversation_instances_conversation_id_fkey
    FOREIGN KEY (conversation_id) REFERENCES public.conversations(id) ON DELETE CASCADE;
ALTER TABLE ONLY public.conversation_instances
    ADD CONSTRAINT conversation_instances_instance_id_fkey
    FOREIGN KEY (instance_id) REFERENCES public.whatsapp_instances(id) ON DELETE CASCADE;
CREATE INDEX idx_conversation_instances_instance
    ON public.conversation_instances (instance_id);
--
-- Name: accounts_subdomain_uniq; Type: INDEX; Schema: public; Owner: -
--
CREATE UNIQUE INDEX accounts_subdomain_uniq ON public.accounts USING btree (subdomain) WHERE (subdomain <> ''::text);
--
-- Name: idx_account_members_user; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_account_members_user ON public.account_members USING btree (user_id);
--
-- Name: idx_agent_actions_conversation; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_agent_actions_conversation ON public.agent_actions USING btree (conversation_id, created_at);
--
-- Name: idx_audit_log_account_created; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_audit_log_account_created ON public.audit_log USING btree (account_id, created_at DESC);
--
-- Name: idx_automation_rules_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_automation_rules_account ON public.automation_rules USING btree (account_id, sort);
--
-- Name: idx_automation_runs_rule; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_automation_runs_rule ON public.automation_runs USING btree (rule_id, created_at DESC);
--
-- Name: idx_conversations_account; Type: INDEX; Schema: public; Owner: -
--
CREATE INDEX idx_conversations_account ON public.conversations USING btree (account_id, last_message_at DESC);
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
-- PostgreSQL database dump complete
--
\unrestrict w12zEu0uBUwDMgCLJbU48mwLsj7apTZ1sWmhXozZSiIx8SQvdd9RpmZ6piD9dvX
