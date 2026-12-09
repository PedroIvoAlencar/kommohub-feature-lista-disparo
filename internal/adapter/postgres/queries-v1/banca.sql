-- A banca de modelos: leitura pura, para reencenar momentos reais.

-- ListarMomentosDaBancaV1 acha os momentos em que o agente respondeu a um
-- lead: a PRIMEIRA mensagem da IA depois de uma fala do lead. "Primeira"
-- importa — com o ritmo natural a resposta sai em duas ou três bolhas, e só a
-- primeira marca o instante em que o turno começou; as outras têm a própria
-- IA como mensagem anterior e ficam de fora pelo filtro do lateral.
-- name: ListarMomentosDaBancaV1 :many
SELECT r.conversation_id, r.id AS resposta_id, r.created_at AS respondida_em,
       r.body AS resposta, r.type AS tipo_da_resposta,
       l.body AS fala_do_lead, l.transcription AS transcricao_do_lead, l.type AS tipo_do_lead
FROM messages r
JOIN LATERAL (
  SELECT p.body, p.transcription, p.type, p.direction, p.author
  FROM messages p
  WHERE p.conversation_id = r.conversation_id AND p.account_id = r.account_id
    AND p.created_at < r.created_at
  ORDER BY p.created_at DESC
  LIMIT 1
) l ON true
WHERE r.account_id = @account_id AND r.author = 'ai' AND r.direction = 'out'
  AND r.created_at >= @desde
  AND l.direction = 'in' AND l.author = 'lead'
ORDER BY r.created_at DESC
LIMIT @lim;

-- ListarConversasComGabaritoV1 acha as conversas cuja ficha tem campo que uma
-- PESSOA preencheu — é o gabarito da trilha de extração: o que o atendente
-- gravou à mão é o valor certo com que o modelo é comparado.
-- name: ListarConversasComGabaritoV1 :many
SELECT v.conversation_id, count(*)::int AS campos
FROM custom_field_values v
JOIN custom_fields f ON f.id = v.field_id
WHERE v.account_id = @account_id AND v.filled_by = 'human' AND v.value <> ''
  AND f.ai_fill_enabled
GROUP BY v.conversation_id
ORDER BY max(v.updated_at) DESC
LIMIT @lim;
