-- O CRM nativo: em conta sem Kommo, a etapa vive na conversa e o valor de
-- campo vive em custom_field_values. Estas queries são o chão disso.

-- PrimeiraEtapaDaContaV1 é onde a conversa NASCE no CRM nativo: o primeiro
-- funil da conta (menor sort) e a primeira etapa dele. Sem funil criado, a
-- conversa segue nascendo sem etapa — como hoje.
-- name: PrimeiraEtapaDaContaV1 :one
SELECT s.id, s.name AS etapa, p.name AS funil
FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.account_id = @account_id
ORDER BY p.sort, p.id, s.sort, s.id
LIMIT 1;

-- SalvarValorCampoV1 é o upsert da ficha: IA e equipe escrevem por aqui, e a
-- autoria fica registrada — a ficha mostra quem preencheu.
-- name: SalvarValorCampoV1 :exec
INSERT INTO custom_field_values (account_id, conversation_id, field_id, value, filled_by)
VALUES (@account_id, @conversation_id, @field_id, @value, @filled_by)
ON CONFLICT (conversation_id, field_id)
DO UPDATE SET value = EXCLUDED.value, filled_by = EXCLUDED.filled_by, updated_at = now();

-- name: LimparValorCampoV1 :exec
DELETE FROM custom_field_values
WHERE conversation_id = @conversation_id AND field_id = @field_id AND account_id = @account_id;

-- ListarValoresDaConversaV1 traz a ficha local inteira, já com a definição do
-- campo — é o que monta o lead_card e o que a reavaliação lê para respeitar o
-- que já está preenchido.
-- name: ListarValoresDaConversaV1 :many
SELECT v.field_id, v.value, v.filled_by, v.updated_at, f.name, f.field_type
FROM custom_field_values v
JOIN custom_fields f ON f.id = v.field_id
WHERE v.account_id = @account_id AND v.conversation_id = @conversation_id
ORDER BY f.sort, f.name;
