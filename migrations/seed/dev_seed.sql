-- ============================================================================
-- KommoHub v2 — seed de DESENVOLVIMENTO
-- ============================================================================
--
-- Fora da sequência do goose de propósito: isto não é schema, é dado de
-- conveniência. O docker-compose roda depois das migrations:
--
--     psql "$DATABASE_URL" -f migrations/seed/dev_seed.sql
--
-- Objetivo: `docker compose up` e o painel já abre com dados coerentes — uma
-- agência, um admin, duas contas de cliente, um funil com etapas, campos
-- personalizados (incluindo dois com preenchimento por IA), tags, um agente
-- configurado com tools, uma automação, uma cadência e uma conversa com
-- mensagens. Nada de mock no bundle (lacuna 25): o dado é real, ele só nasce
-- aqui.
--
-- ⚠️  NUNCA rode isto fora de desenvolvimento. A senha é pública.
--
-- Login:  admin@kommohub.local  /  kommohub123
--
-- Idempotente: `ON CONFLICT DO NOTHING` em tudo, UUIDs fixos. Rodar duas vezes
-- não duplica e não estoura.
--
-- Roda como dono do schema (o role das migrations), que ignora o RLS — por isso
-- não precisa de `SET LOCAL app.current_account`.
-- ============================================================================

BEGIN;

-- Em dev o role da aplicação precisa de senha para o pool conectar. Em produção
-- isto é IAM auth do RDS e este bloco não existe.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_app') THEN
        EXECUTE 'ALTER ROLE kommohub_app WITH PASSWORD ''kommohub_app_dev''';
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kommohub_migrator') THEN
        EXECUTE 'ALTER ROLE kommohub_migrator WITH PASSWORD ''kommohub_migrator_dev''';
    END IF;
END
$$;

-- ---------------------------------------------------------------- org + usuários

INSERT INTO orgs (id, name, plan) VALUES
    ('01900000-0000-7000-8000-000000000001', 'Agência BS7', 'pro')
ON CONFLICT (id) DO NOTHING;

-- Hash argon2id real de "kommohub123", no formato PHC que a aplicação Go lê:
--   $argon2id$v=19$m=<KiB>,t=<iterações>,p=<paralelismo>$<salt_b64>$<hash_b64>
-- Parâmetros: m=65536 (64 MiB), t=3, p=4, 32 bytes de saída.
-- O salt é fixo aqui **porque é seed de desenvolvimento**; em produção cada
-- usuário recebe 16 bytes de crypto/rand.
--
-- Para regenerar (golang.org/x/crypto/argon2 já está no go.mod):
--   key := argon2.IDKey([]byte(senha), salt, 3, 64*1024, 4, 32)
--   fmt.Printf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s\n", argon2.Version,
--       65536, 3, 4, b64(salt), b64(key))   // b64 = base64.RawStdEncoding
INSERT INTO users (id, org_id, email, password_hash, name, is_super_admin) VALUES
    ('01900000-0000-7000-8000-000000000010',
     '01900000-0000-7000-8000-000000000001',
     'admin@kommohub.local',
     '$argon2id$v=19$m=65536,t=3,p=4$a29tbW9odWItZGV2LXNhbA$eBPmULjr/9aEN2vY+xxBQd9ypo91mW8nQWl75rF8s3s',
     'Admin do Dev',
     true),
    ('01900000-0000-7000-8000-000000000011',
     '01900000-0000-7000-8000-000000000001',
     'operador@kommohub.local',
     '$argon2id$v=19$m=65536,t=3,p=4$a29tbW9odWItZGV2LXNhbA$eBPmULjr/9aEN2vY+xxBQd9ypo91mW8nQWl75rF8s3s',
     'Operador do Dev',
     false)
ON CONFLICT (id) DO NOTHING;

-- ---------------------------------------------------------------- contas

-- Conta 1: modo `kommo` — o caminho completo, com CRM.
-- Conta 2: modo `solo`  — só WhatsApp, para exercitar o wizard sem Kommo.
-- Os segredos (`*_enc`) ficam NULL: quem configura é o painel, que é justamente
-- o fluxo que o dev precisa testar.
INSERT INTO accounts (id, org_id, name, mode, subdomain, kommo_status, whatsapp_status, color, initials) VALUES
    ('01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000001',
     'Clínica Vetor', 'kommo', 'clinicavetor', 'not_configured', 'disconnected', '#2563EB', 'CV'),
    ('01900000-0000-7000-8000-000000000101',
     '01900000-0000-7000-8000-000000000001',
     'Studio Nove', 'solo', NULL, 'not_configured', 'disconnected', '#0F766E', 'SN')
ON CONFLICT (id) DO NOTHING;

INSERT INTO account_settings (account_id, openai_source, retention_days, monthly_budget_cents) VALUES
    ('01900000-0000-7000-8000-000000000100', 'global', 365, 5000),
    ('01900000-0000-7000-8000-000000000101', 'global', 180, 2000)
ON CONFLICT (account_id) DO NOTHING;

INSERT INTO memberships (user_id, account_id, role) VALUES
    ('01900000-0000-7000-8000-000000000010', '01900000-0000-7000-8000-000000000100', 'admin'),
    ('01900000-0000-7000-8000-000000000010', '01900000-0000-7000-8000-000000000101', 'admin'),
    ('01900000-0000-7000-8000-000000000011', '01900000-0000-7000-8000-000000000100', 'operator')
ON CONFLICT (user_id, account_id) DO NOTHING;

-- ---------------------------------------------------------------- funil e etapas

INSERT INTO pipelines (id, account_id, external_id, name, sort, is_main, sync_state) VALUES
    ('01900000-0000-7000-8000-000000000200',
     '01900000-0000-7000-8000-000000000100', 7000001, 'Comercial', 0, true, 'synced')
ON CONFLICT (id) DO NOTHING;

INSERT INTO stages (id, account_id, pipeline_id, external_id, name, color, sort, is_terminal, sync_state) VALUES
    ('01900000-0000-7000-8000-000000000210', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000200', 7100001, 'Novo lead',   '#94A3B8', 0, false, 'synced'),
    ('01900000-0000-7000-8000-000000000211', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000200', 7100002, 'Qualificação','#3B82F6', 1, false, 'synced'),
    ('01900000-0000-7000-8000-000000000212', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000200', 7100003, 'Agendamento', '#8B5CF6', 2, false, 'synced'),
    ('01900000-0000-7000-8000-000000000213', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000200', 7100004, 'Fechamento',  '#22C55E', 3, false, 'synced'),
    ('01900000-0000-7000-8000-000000000214', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000200', 7100005, 'Perdido',     '#EF4444', 4, true,  'synced')
ON CONFLICT (id) DO NOTHING;

-- ---------------------------------------------------------------- campos e tags

-- Note os dois últimos: `ai_fill_enabled` com instrução. É o diferencial do
-- produto (§2.4) e o que o dev precisa ver funcionando no primeiro dia.
INSERT INTO custom_fields
    (id, account_id, entity, external_id, name, field_type, options, required, sort,
     ai_fill_enabled, ai_fill_instruction, sync_state)
VALUES
    ('01900000-0000-7000-8000-000000000300', '01900000-0000-7000-8000-000000000100',
     'lead', 7200001, 'Origem', 'select',
     '[{"external_id": 1, "value": "WhatsApp"},
       {"external_id": 2, "value": "Instagram"},
       {"external_id": 3, "value": "Indicação"}]',
     false, 0, false, NULL, 'synced'),

    ('01900000-0000-7000-8000-000000000301', '01900000-0000-7000-8000-000000000100',
     'lead', 7200002, 'Orçamento', 'number', '[]',
     false, 1, true,
     'Extraia o valor em reais que o lead menciona poder investir. Só preencha se ele disser um número; nunca estime.',
     'synced'),

    ('01900000-0000-7000-8000-000000000302', '01900000-0000-7000-8000-000000000100',
     'lead', 7200003, 'Data de Avaliação', 'datetime', '[]',
     false, 2, true,
     'Quando o lead confirmar dia e hora da avaliação, grave a data completa. Se ele disser só "amanhã de manhã", pergunte o horário antes de preencher.',
     'synced'),

    ('01900000-0000-7000-8000-000000000303', '01900000-0000-7000-8000-000000000100',
     'contact', 7200004, 'E-mail', 'text', '[]',
     false, 0, false, NULL, 'synced')
ON CONFLICT (id) DO NOTHING;

INSERT INTO tags (id, account_id, external_id, entity, name, sync_state) VALUES
    ('01900000-0000-7000-8000-000000000310', '01900000-0000-7000-8000-000000000100', 7300001, 'lead', 'vip',       'synced'),
    ('01900000-0000-7000-8000-000000000311', '01900000-0000-7000-8000-000000000100', 7300002, 'lead', 'urgente',   'synced'),
    ('01900000-0000-7000-8000-000000000312', '01900000-0000-7000-8000-000000000100', 7300003, 'lead', 'sem-perfil','synced')
ON CONFLICT (id) DO NOTHING;

-- ---------------------------------------------------------------- agente

INSERT INTO agent_versions (id, account_id, version, note, author_id, body) VALUES
    ('01900000-0000-7000-8000-000000000400',
     '01900000-0000-7000-8000-000000000100', 1, 'Versão inicial do seed',
     '01900000-0000-7000-8000-000000000010',
     'Você é a atendente da {{empresa}} no WhatsApp.

Objetivo: qualificar o lead e agendar uma avaliação.

Regras:
- Responda em português do Brasil, no máximo 3 frases por mensagem.
- Nunca invente preço, prazo ou disponibilidade de agenda.
- O lead se chama {{nome_lead}} e está na etapa {{etapa_atual}} do funil {{funil}}.
- Campos ainda em branco na ficha: {{campos_pendentes}}. Colete-os naturalmente
  ao longo da conversa, um por vez, sem parecer formulário.
- Assim que o lead confirmar dia e hora, mova o card para Agendamento.
- Se o lead pedir para falar com uma pessoa, ou demonstrar irritação, escale
  para humano imediatamente e avise que alguém vai assumir.')
ON CONFLICT (id) DO NOTHING;

INSERT INTO agents
    (id, account_id, active, model, temperature, debounce_seconds, max_tool_calls,
     business_start, business_end, business_days, timezone, respond_outside_hours,
     opt_out_words, system_prompt, current_version_id)
VALUES
    ('01900000-0000-7000-8000-000000000410',
     '01900000-0000-7000-8000-000000000100',
     true, 'gpt-4o-mini', 0.30, 8, 6,
     '08:00', '18:00', ARRAY[1,2,3,4,5]::smallint[], 'America/Sao_Paulo', false,
     ARRAY['parar', 'sair', 'descadastrar', 'não quero mais']::text[],
     (SELECT body FROM agent_versions WHERE id = '01900000-0000-7000-8000-000000000400'),
     '01900000-0000-7000-8000-000000000400')
ON CONFLICT (id) DO NOTHING;

-- Registry de tools. `writes` é o que o playground usa para mostrar o que
-- *seria* executado sem executar.
INSERT INTO agent_tools (account_id, name, enabled, description, default_description, writes, sort) VALUES
    ('01900000-0000-7000-8000-000000000100', 'mover_card', true,
     'Move o card do lead para outra etapa do funil. Use quando o lead avançar de fato — não use por otimismo.',
     'Move o card do lead para outra etapa do funil.', true, 0),
    ('01900000-0000-7000-8000-000000000100', 'preencher_campo', true,
     'Grava um valor num campo da ficha do lead. Só use com informação que o lead disse explicitamente.',
     'Grava um valor num campo da ficha do lead.', true, 1),
    ('01900000-0000-7000-8000-000000000100', 'adicionar_tag', true,
     'Adiciona uma tag ao lead.',
     'Adiciona uma tag ao lead.', true, 2),
    ('01900000-0000-7000-8000-000000000100', 'agendar_followup', true,
     'Inscreve o lead numa cadência de follow-up quando ele some no meio da conversa.',
     'Inscreve o lead numa cadência de follow-up.', true, 3),
    ('01900000-0000-7000-8000-000000000100', 'notificar_equipe', true,
     'Cria um alerta na central para a equipe olhar.',
     'Cria um alerta na central para a equipe.', true, 4),
    ('01900000-0000-7000-8000-000000000100', 'escalar_para_humano', true,
     'Passa a conversa para um atendente humano e para de responder.',
     'Passa a conversa para um atendente humano.', true, 5),
    ('01900000-0000-7000-8000-000000000100', 'buscar_ficha_lead', true,
     'Lê a ficha atual do lead no CRM.',
     'Lê a ficha atual do lead no CRM.', false, 6)
ON CONFLICT (account_id, name) DO NOTHING;

-- ---------------------------------------------------------------- cadência

INSERT INTO cadences (id, account_id, name, description, active,
                      stop_on_reply, stop_on_stage, stop_on_optout, business_hours_only) VALUES
    ('01900000-0000-7000-8000-000000000500', '01900000-0000-7000-8000-000000000100',
     'Reengajamento 3 toques', 'Para quem parou de responder na qualificação.',
     true, true, true, true, true)
ON CONFLICT (id) DO NOTHING;

INSERT INTO cadence_steps (id, account_id, cadence_id, sort, wait_minutes, message_template) VALUES
    ('01900000-0000-7000-8000-000000000510', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000500', 0, 1440,
     'Oi {{nome_lead}}! Vi que nossa conversa parou por aqui. Ainda faz sentido falarmos sobre a avaliação?'),
    ('01900000-0000-7000-8000-000000000511', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000500', 1, 2880,
     'Passando só para deixar registrado: tenho horários abertos essa semana. Quer que eu segure um para você?'),
    ('01900000-0000-7000-8000-000000000512', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000500', 2, 5760,
     'Último toque, prometo :) Se preferir que eu pare de mandar mensagem, é só responder "parar".')
ON CONFLICT (id) DO NOTHING;

-- ---------------------------------------------------------------- automações

-- ⚑ Repare que as referências são UUIDs locais, com `label` só para exibição —
-- é a lacuna 11 resolvida na prática. Renomear "Agendamento" no Kommo atualiza
-- o label no próximo sync e a regra continua valendo.
INSERT INTO automations (id, account_id, name, description, trigger_type, trigger_config, conditions, actions, active) VALUES
    ('01900000-0000-7000-8000-000000000600', '01900000-0000-7000-8000-000000000100',
     'Sumiu na qualificação → reengajar',
     'Se o lead não responde há 24 h e ainda está em Qualificação, entra na cadência.',
     'sem_resposta',
     '{"hours": 24}',
     '[{"field": "stage", "op": "eq", "value": "01900000-0000-7000-8000-000000000211", "label": "Qualificação"}]',
     '[{"type": "iniciar_cadencia",
        "args": {"cadence_id": "01900000-0000-7000-8000-000000000500", "label": "Reengajamento 3 toques"}}]',
     true),

    ('01900000-0000-7000-8000-000000000601', '01900000-0000-7000-8000-000000000100',
     'Chegou em Fechamento → avisar a equipe',
     'Marca como vip e cria um alerta quando o card entra em Fechamento.',
     'etapa_alterada',
     '{"pipeline_id": "01900000-0000-7000-8000-000000000200", "label": "Comercial"}',
     '[{"field": "stage", "op": "eq", "value": "01900000-0000-7000-8000-000000000213", "label": "Fechamento"}]',
     '[{"type": "adicionar_tag",
        "args": {"tag_id": "01900000-0000-7000-8000-000000000310", "label": "vip"}},
       {"type": "notificar_admin",
        "args": {"level": "warning", "message": "Lead entrou em Fechamento — assumir o atendimento."}}]',
     true),

    ('01900000-0000-7000-8000-000000000602', '01900000-0000-7000-8000-000000000100',
     'Filtro: a IA só atende o funil Comercial',
     'Gatilho `responder_lead` não executa ações — decide quem a IA atende.',
     'responder_lead',
     '{}',
     '[{"field": "funnel", "op": "eq", "value": "01900000-0000-7000-8000-000000000200", "label": "Comercial"}]',
     '[]',
     true)
ON CONFLICT (id) DO NOTHING;

-- ---------------------------------------------------------------- inteligência

INSERT INTO audit_guidelines (account_id, guidelines, updated_by) VALUES
    ('01900000-0000-7000-8000-000000000100',
     'A atendente deve:
1. cumprimentar pelo nome e se identificar como assistente da clínica;
2. nunca prometer resultado clínico, preço fechado ou prazo de agenda;
3. oferecer o agendamento em até 3 mensagens;
4. escalar para humano ao primeiro sinal de reclamação ou insatisfação;
5. respeitar imediatamente qualquer pedido de parar o contato.',
     '01900000-0000-7000-8000-000000000010')
ON CONFLICT (account_id) DO NOTHING;

INSERT INTO digest_config (account_id, enabled, hour, sections, instruction) VALUES
    ('01900000-0000-7000-8000-000000000100', true, 19,
     '{"numbers": true, "sentiment": true, "audit": true, "highlights": true, "ops_alerts": true}',
     'Seja direto. Comece pelos números, depois o que precisa de ação humana amanhã cedo.')
ON CONFLICT (account_id) DO NOTHING;

INSERT INTO digest_recipients (id, account_id, name, phone) VALUES
    ('01900000-0000-7000-8000-000000000700', '01900000-0000-7000-8000-000000000100', 'Ricardo', '+5511999990001')
ON CONFLICT (id) DO NOTHING;

-- ---------------------------------------------------------------- preferências de notificação

INSERT INTO notification_prefs (account_id, event, channel, enabled)
SELECT '01900000-0000-7000-8000-000000000100'::uuid, e, c,
       -- painel sempre; e-mail só nos eventos operacionais críticos; WhatsApp
       -- só no que acorda alguém de madrugada.
       CASE
           WHEN c = 'panel'    THEN true
           WHEN c = 'email'    THEN e IN ('wa_disconnected', 'sync_failure', 'budget_exceeded')
           WHEN c = 'whatsapp' THEN e IN ('wa_disconnected', 'daily_summary')
       END
FROM unnest(enum_range(NULL::notification_event)) AS e,
     unnest(enum_range(NULL::notification_channel)) AS c
ON CONFLICT (account_id, event, channel) DO NOTHING;

-- ---------------------------------------------------------------- conversa de exemplo

INSERT INTO conversations
    (id, account_id, external_lead_id, phone, name, pipeline_id, stage_id,
     status, paused, last_message_at, last_inbound_at, last_outbound_at)
VALUES
    ('01900000-0000-7000-8000-000000000800', '01900000-0000-7000-8000-000000000100',
     8800001, '+5511988887777', 'Marina Alves',
     '01900000-0000-7000-8000-000000000200', '01900000-0000-7000-8000-000000000211',
     'ai_active', false, now() - interval '5 minutes', now() - interval '6 minutes', now() - interval '5 minutes')
ON CONFLICT (id) DO NOTHING;

-- `created_at` explícito e recente: precisa cair numa partição existente. As
-- partições dos próximos 6 meses foram criadas em 00005, e a DEFAULT segura
-- qualquer coisa fora do intervalo.
--
-- Aqui o `ON CONFLICT` não serve para idempotência: a PK é (id, created_at) e o
-- `created_at` é relativo a now(), então numa segunda execução a chave é outra e
-- as mensagens duplicariam. Apagar a thread antes é o que torna o bloco
-- repetível de verdade.
DELETE FROM messages WHERE conversation_id = '01900000-0000-7000-8000-000000000800';

INSERT INTO messages
    (id, account_id, conversation_id, external_id, author, type, body, tokens_in, tokens_out, created_at)
VALUES
    ('01900000-0000-7000-8000-000000000810', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000800', 'wamid.seed.001', 'lead', 'text',
     'Oi, vi o anúncio de vocês. Como funciona a avaliação?', NULL, NULL, now() - interval '10 minutes'),
    ('01900000-0000-7000-8000-000000000811', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000800', NULL, 'ai', 'text',
     'Oi, Marina! Sou a assistente da Clínica Vetor. A avaliação é presencial e leva cerca de 40 minutos. Você prefere de manhã ou à tarde?',
     1840, 62, now() - interval '9 minutes'),
    ('01900000-0000-7000-8000-000000000812', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000800', 'wamid.seed.002', 'lead', 'text',
     'De manhã. E qual o valor?', NULL, NULL, now() - interval '6 minutes'),
    ('01900000-0000-7000-8000-000000000813', '01900000-0000-7000-8000-000000000100',
     '01900000-0000-7000-8000-000000000800', NULL, 'ai', 'text',
     'O valor eu prefiro que a equipe confirme com você, porque varia conforme o caso. Consigo te encaixar quinta às 9h — fica bom?',
     2110, 48, now() - interval '5 minutes')
ON CONFLICT DO NOTHING;

-- Custo de IA do dia (lacuna 8): o dashboard já abre com número real.
INSERT INTO ai_usage (account_id, day, model, tokens_in, tokens_out, cost_cents, requests) VALUES
    ('01900000-0000-7000-8000-000000000100', current_date, 'gpt-4o-mini', 3950, 110, 3, 2)
ON CONFLICT (account_id, day, model) DO UPDATE
    SET tokens_in  = excluded.tokens_in,
        tokens_out = excluded.tokens_out,
        cost_cents = excluded.cost_cents,
        requests   = excluded.requests;

INSERT INTO notifications (id, account_id, level, category, event, title, body, link) VALUES
    ('01900000-0000-7000-8000-000000000900', '01900000-0000-7000-8000-000000000100',
     'info', 'system', NULL,
     'Ambiente de desenvolvimento pronto',
     'Seed aplicado. Conecte o Kommo e o WhatsApp em Configurações para exercitar o fluxo completo.',
     '/configuracoes')
ON CONFLICT (id) DO NOTHING;

COMMIT;

\echo ''
\echo '  Seed aplicado.'
\echo '  Login: admin@kommohub.local / kommohub123'
\echo ''
