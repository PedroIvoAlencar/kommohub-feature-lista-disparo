-- Motor de regras: automações e histórico de execuções.
--
-- ⚑ Lacuna 11 — referências por ID, não por nome.
-- No v1 uma regra guardava `"field:Data de Avaliação"`, a tag `"vip"` e a etapa
-- `"Fechamento"` como texto. Renomear qualquer uma dessas coisas no Kommo
-- quebrava a regra **em silêncio**: nada falhava, a condição simplesmente
-- parava de casar. Na v2 o ID é a verdade e o `label` é cache de exibição:
--
--   {"stage_id": "018f…", "label": "Fechamento"}
--
-- O ID aponta para o UUID local (stages.id, tags.id, custom_fields.id,
-- cadences.id) — não para o `external_id` do Kommo, que também pode mudar num
-- reimport. Renomear a etapa no Kommo atualiza o `label` no próximo sync e a
-- regra continua valendo.
--
-- ⚑ Lacuna 12 — `trigger_config` é JSONB de verdade.
-- No v1 era `trigger_desc`: uma **string contendo JSON**, com parse defensivo em
-- três lugares do frontend. Não era indexável, não era validável, e um JSON
-- malformado só aparecia em runtime. Aqui é JSONB com CHECK estrutural no banco
-- e um schema Go por `trigger_type` validando na escrita.
--
-- O CHECK do banco é deliberadamente **estrutural, não semântico**: garante que
-- é um array de objetos com as chaves obrigatórias. Validar que `stage_id`
-- existe mesmo, ou que o operador combina com o tipo do campo, é trabalho do
-- domínio Go — o banco não deve conhecer a regra de negócio, só recusar lixo.

-- +goose Up

-- ---------------------------------------------------------------- automations

-- +goose StatementBegin
CREATE TABLE automations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,

    name        text NOT NULL CHECK (length(btrim(name)) > 0),
    description text,

    trigger_type   trigger_type NOT NULL,
    trigger_config jsonb NOT NULL DEFAULT '{}',

    conditions  jsonb NOT NULL DEFAULT '[]',
    actions     jsonb NOT NULL DEFAULT '[]',

    active      boolean NOT NULL DEFAULT true,
    exec_count  bigint  NOT NULL DEFAULT 0 CHECK (exec_count >= 0),
    last_run_at timestamptz,

    -- URL de webhook exclusiva da regra, para ser acionada pelo Salesbot /
    -- Pipeline Digital do Kommo (§2.7). Rotacionável sem recriar a regra.
    webhook_token text NOT NULL DEFAULT encode(gen_random_bytes(24), 'hex'),

    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    -- ⚑ trigger_config é um OBJETO JSON, nunca uma string com JSON dentro.
    CONSTRAINT automations_trigger_config_is_object
        CHECK (jsonb_typeof(trigger_config) = 'object'),

    -- ⚑ conditions é um ARRAY de objetos, e todo elemento tem field/op/value.
    CONSTRAINT automations_conditions_is_array
        CHECK (jsonb_typeof(conditions) = 'array'),
    CONSTRAINT automations_conditions_shape
        CHECK (
            jsonb_array_length(
                jsonb_path_query_array(
                    conditions,
                    '$[*] ? (@.type() == "object"
                             && @.field.type() == "string"
                             && @.op.type()    == "string"
                             && exists(@.value))'
                )
            ) = jsonb_array_length(conditions)
        ),

    -- ⚑ actions é um ARRAY de objetos, e todo elemento tem type/args.
    CONSTRAINT automations_actions_is_array
        CHECK (jsonb_typeof(actions) = 'array'),
    CONSTRAINT automations_actions_shape
        CHECK (
            jsonb_array_length(
                jsonb_path_query_array(
                    actions,
                    '$[*] ? (@.type() == "object"
                             && @.type.type()  == "string"
                             && @.args.type() == "object")'
                )
            ) = jsonb_array_length(actions)
        ),

    -- `responder_lead` não é gatilho: é o filtro de quem a IA atende. Uma regra
    -- de filtro sem nenhum critério deixaria a IA sem ninguém para atender.
    CONSTRAINT automations_filter_needs_conditions
        CHECK (trigger_type <> 'responder_lead' OR jsonb_array_length(conditions) > 0)
);
-- +goose StatementEnd

CREATE UNIQUE INDEX automations_webhook_token_key ON automations (webhook_token);

-- O índice que o motor de eventos varre: chegou `message.received` da conta X,
-- quais regras ativas desse gatilho existem? Parcial em `active` porque regra
-- desligada nunca é candidata — e regra desligada é comum (é assim que o
-- operador testa).
CREATE INDEX automations_account_trigger_idx
    ON automations (account_id, trigger_type)
    WHERE active;

CREATE INDEX automations_account_idx ON automations (account_id, created_at DESC);

-- Os três COMMENT abaixo têm ponto e vírgula e dollar-quote no corpo do texto.
-- Sem StatementBegin/End o goose parte o statement no primeiro `;` e manda um
-- fragmento para o Postgres.
-- +goose StatementBegin
COMMENT ON COLUMN automations.trigger_config IS
$c$⚑ Lacuna 12. JSONB validado por schema Go, um por trigger_type:
  agendado          {"anchor":"field"|"lead_created","field_id":uuid,"label":text,
                     "offset":int,"unit":"minute"|"hour"|"day","direction":"before"|"after"}
  periodico         {"every_minutes":int,"batch_limit":int}
  sem_resposta      {"hours":int}
  etapa_alterada    {"pipeline_id":uuid,"label":text}
  mensagem_recebida {}  mensagem_enviada {}  lead_criado {}  responder_lead {}$c$;
-- +goose StatementEnd

-- +goose StatementBegin
COMMENT ON COLUMN automations.conditions IS
$c$⚑ Lacuna 11. Array de {"field","op","value","label"}.
  field: mensagem | tag | funnel | stage | old_stage | name | horas
  op:    contains | eq | ne | gte | lte  (enum condition_operator)
  value: para funnel/stage/tag é o UUID local (pipelines.id, stages.id, tags.id);
         para mensagem/name é texto; para horas é número.
  label: nome legível, só para exibição. O ID é a verdade — renomear no Kommo
         atualiza o label e a regra continua valendo.$c$;
-- +goose StatementEnd

-- +goose StatementBegin
COMMENT ON COLUMN automations.actions IS
$c$⚑ Lacuna 11. Array de {"type": action_type, "args": {...}} com IDs, nunca nomes:
  enviar_mensagem_template {"template":text}
  iniciar_cadencia         {"cadence_id":uuid,"label":text}
  parar_cadencia           {"cadence_id":uuid,"label":text}
  mover_card               {"stage_id":uuid,"label":text}
  adicionar_tag            {"tag_id":uuid,"label":text}
  preencher_campo          {"field_id":uuid,"label":text,"value":text}
  notificar_admin          {"level":notification_level,"message":text}
  toggle_agente            {"enabled":bool}
  chamar_webhook_externo   {"url":text,"method":text,"headers":{}}
  reavaliar_ficha          {}
  reavaliar_ficha_etapa    {}$c$;
-- +goose StatementEnd

CREATE TRIGGER automations_set_updated_at
    BEFORE UPDATE ON automations
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ---------------------------------------------------------------- automation_runs

-- Histórico de execuções (§2.7). É a única forma de responder "por que essa
-- regra não disparou?" — que é a pergunta que todo motor de automação recebe.
CREATE TABLE automation_runs (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id    uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    -- NULL em gatilho `periodico`, que roda em lote sem conversa específica.
    conversation_id uuid REFERENCES conversations (id) ON DELETE SET NULL,

    ok          boolean NOT NULL,
    -- Por ação: [{"type":"mover_card","ok":true,"detail":"…"}]
    result      jsonb NOT NULL DEFAULT '[]',
    error       text,
    duration_ms integer CHECK (duration_ms IS NULL OR duration_ms >= 0),

    created_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT automation_runs_result_is_array
        CHECK (jsonb_typeof(result) = 'array')
);

CREATE INDEX automation_runs_automation_idx
    ON automation_runs (automation_id, created_at DESC);
CREATE INDEX automation_runs_account_idx
    ON automation_runs (account_id, created_at DESC);
-- "Mostre só o que falhou" é o filtro que o suporte usa primeiro.
CREATE INDEX automation_runs_failures_idx
    ON automation_runs (account_id, created_at DESC)
    WHERE NOT ok;

-- +goose Down

DROP TABLE IF EXISTS automation_runs;
DROP TABLE IF EXISTS automations;
