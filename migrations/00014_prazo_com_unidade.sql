-- +goose Up

-- Os prazos das automações passam a carregar a unidade em que foram escritos.
--
-- Não há DDL aqui: o `trigger_config` é JSONB validado por schema Go, e os
-- passos de cadência continuam agendados por `wait_minutes`. O que muda é o
-- formato documentado — e um COMMENT que descreve um formato que não existe mais
-- é pior do que nenhum, porque a próxima pessoa acredita nele.
--
-- O campo numérico antigo continua obrigatório em cada gatilho, gravado como
-- espelho da duração. É o que permite ligar a unidade sem migrar nenhuma das
-- regras já gravadas: quem tem só o número continua sendo lido em horas ou
-- minutos, como sempre foi.

-- +goose StatementBegin
COMMENT ON COLUMN automations.trigger_config IS
$c$⚑ Lacuna 12. JSONB validado por schema Go, um por trigger_type.

  duracao           {"valor":int,"unidade":"minuto"|"hora"|"dia"}
                    O sinal do valor só é significativo no deslocamento do
                    gatilho agendado, onde negativo é antes da âncora.

  agendado          {"anchor":"field"|"lead_created","field_id":uuid,"label":text,
                     "offset_minutes":int,"deslocamento":duracao}
  periodico         {"interval_minutes":int,"intervalo":duracao,"batch_limit":int}
  sem_resposta      {"hours":int,"espera":duracao}
  etapa_alterada    {"pipeline_id":uuid,"label":text}
  mensagem_recebida {}  mensagem_enviada {}  lead_criado {}  responder_lead {}

Os três prazos existem em dois campos ao mesmo tempo. A duração é a fonte da
verdade quando está presente; o campo numérico é o espelho, mantido porque o
acervo da v1 só tem ele. Onde há âncora real, o dia é somado pelo calendário e
não como 24 horas fixas.$c$;
-- +goose StatementEnd

-- +goose StatementBegin
COMMENT ON COLUMN automations.conditions IS
$c$⚑ Lacuna 11. Array de {"field","op","value","label","unidade"}.
  field: mensagem | tag | funil | etapa | etapa_anterior | nome | horas | campo |
         tarefa_aberta | tarefa_vencida | tarefa_vence_em_horas |
         tarefa_criada_ha_horas
  op:    contains | eq | ne | gte | lte  (enum condition_operator)
  value: para funnel/stage/tag é o UUID local (pipelines.id, stages.id, tags.id);
         para mensagem/name é texto; para os campos de tempo é número.
  label: nome legível, só para exibição. O ID é a verdade — renomear no Kommo
         atualiza o label e a regra continua valendo.
  unidade: unidade em que `value` foi escrito, nos três campos de tempo (horas,
         tarefa_vence_em_horas, tarefa_criada_ha_horas). O servidor converte para
         horas antes de comparar. Ausente significa hora, que é como o acervo da
         v1 está gravado.$c$;
-- +goose StatementEnd

COMMENT ON COLUMN cadence_steps.wait_minutes IS
    'Espera desde o passo anterior. É o que agenda o envio. A unidade que o '
    'operador escolheu não é gravada: a API a devolve escolhendo a maior unidade '
    'que divide o valor exato (4320 → 3 dias), e um passo antigo passa a aparecer '
    'em dias sem backfill nenhum. As três unidades são exatas em minutos, então a '
    'volta não é ambígua.';

-- +goose Down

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
  field: mensagem | tag | funil | etapa | etapa_anterior | nome | horas
  op:    contains | eq | ne | gte | lte  (enum condition_operator)
  value: para funnel/stage/tag é o UUID local (pipelines.id, stages.id, tags.id);
         para mensagem/name é texto; para horas é número.
  label: nome legível, só para exibição. O ID é a verdade — renomear no Kommo
         atualiza o label e a regra continua valendo.$c$;
-- +goose StatementEnd

COMMENT ON COLUMN cadence_steps.wait_minutes IS NULL;
