-- O tick das automações: as buscas por janela de tempo dos gatilhos
-- sem_resposta, periodico e agendado. O tick roda a cada N minutos e cada
-- consulta pega só as conversas cujo MOMENTO de disparo caiu na última janela —
-- deduplicação stateless: a janela seguinte não revê o que esta viu.

-- ListarConversasSemRespostaV1: o lead está em silêncio — nós respondemos a
-- última fala dele e ele não voltou, e esse silêncio envelheceu para dentro da
-- janela [de, ate).
--
-- A âncora (respondido_em) é a PRIMEIRA mensagem nossa DEPOIS da última fala do
-- lead — o instante em que a bola passou para ele. Ela resolve os três casos
-- que as âncoras anteriores erravam:
--   · last_message_at rearmava a cada mensagem NOSSA, inclusive a da própria
--     automação: "6h sem resposta" mandava reativação, a reativação empurrava o
--     relógio, e o lead levava outra a cada 6h para sempre (499 execuções em 23
--     dias). Aqui, mensagens nossas POSTERIORES à primeira resposta não movem a
--     âncora — um disparo por silêncio.
--   · o inbound puro fazia "respondemos tarde" nunca disparar: a janela do
--     inbound já tinha passado quando a resposta saiu. Aqui a âncora É a nossa
--     resposta — atrasada ou não, o prazo conta a partir dela.
--   · o lead falando de novo zera a âncora (a resposta seguinte a esse inbound
--     é outra), que é o rearme que a regra promete.
--
-- Conversa em que o lead nunca falou, ou em que a última fala é DELE (a bola é
-- nossa), fica de fora: respondido_em vem NULL e o JOIN exclui. Reengajar quem
-- nunca respondeu é papel de cadência, não de sem_resposta.
-- (a subquery aparece três vezes porque o analisador do sqlc não enxerga
-- coluna calculada através de CTE nem de subselect com alias; o planner do
-- Postgres resolve cada uma por índice em messages, e o volume é por conta)
-- name: ListarConversasSemRespostaV1 :many
SELECT sqlc.embed(c),
  (SELECT min(m.created_at) FROM messages m
   WHERE m.conversation_id = c.id AND m.direction = 'out'
     AND m.created_at > (SELECT max(m2.created_at) FROM messages m2
                         WHERE m2.conversation_id = c.id AND m2.direction = 'in')
  )::timestamptz AS respondido_em
FROM conversations c
WHERE c.account_id = @account_id
  AND (SELECT min(m.created_at) FROM messages m
       WHERE m.conversation_id = c.id AND m.direction = 'out'
         AND m.created_at > (SELECT max(m2.created_at) FROM messages m2
                             WHERE m2.conversation_id = c.id AND m2.direction = 'in')) >= @de
  AND (SELECT min(m.created_at) FROM messages m
       WHERE m.conversation_id = c.id AND m.direction = 'out'
         AND m.created_at > (SELECT max(m2.created_at) FROM messages m2
                             WHERE m2.conversation_id = c.id AND m2.direction = 'in')) < @ate
ORDER BY c.last_message_at;

-- ListarConversasCriadasEntreV1 sustenta o gatilho agendado com âncora em
-- lead_created: a criação + offset caiu na janela.
-- name: ListarConversasCriadasEntreV1 :many
-- Lead importado de planilha ancora no PRIMEIRO CONTATO, não na importação:
-- "2h depois de criado" não pode disparar mensagem para mil leads que nunca
-- escreveram — a importação não fala com ninguém.
SELECT * FROM conversations c
WHERE c.account_id = @account_id
  AND (
    (c.created_at >= @de AND c.created_at < @ate
       AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id))
    OR EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id
               AND li.first_contact_at >= @de AND li.first_contact_at < @ate)
  )
ORDER BY c.created_at;

-- ListarConversasDaContaV1 é o lote do gatilho periodico (avalia todas as
-- conversas contra as condições da regra), paginado por id.
-- name: ListarConversasDaContaV1 :many
-- Lead importado que ainda não escreveu fica de fora: a regra periódica não
-- pode abordar uma lista que ninguém autorizou a abordar.
SELECT * FROM conversations c
WHERE c.account_id = @account_id AND c.id > @apos
  AND NOT EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL)
ORDER BY c.id
LIMIT @lim;

-- ContarRunsRecentesV1 é a rede de segurança contra disparo duplo quando duas
-- janelas do tick se sobrepõem por segundos (o agendador não é exato): se a
-- regra já rodou há pouco para este lead, não roda de novo.
-- name: ContarRunsRecentesV1 :one
SELECT count(*) FROM automation_runs
WHERE account_id = @account_id AND rule_id = @rule_id
  AND lead_label = @lead_label AND created_at >= @desde;

-- ListarConversasAguardandoRespostaV1 traz as conversas em que a ÚLTIMA fala é
-- do lead e ninguém respondeu — a fila de quem escreveu fora do expediente.
--
-- O recorte por janela existe porque responder às 8h uma mensagem de anteontem
-- é pior do que não responder: o lead já resolveu a vida. E o LIMIT é o freio
-- da rajada — vinte respostas saindo no mesmo minuto num canal não oficial é
-- como se perde um número.
-- name: ListarConversasAguardandoRespostaV1 :many
SELECT c.* FROM conversations c
WHERE c.account_id = @account_id
  AND NOT c.paused AND NOT c.human
  AND c.last_message_at >= @desde
  AND (SELECT m.direction FROM messages m
       WHERE m.conversation_id = c.id
       ORDER BY m.created_at DESC LIMIT 1) = 'in'
ORDER BY c.last_message_at
LIMIT @lim;

-- ListarConversasComLeadAguardandoEquipeV1 sustenta o gatilho
-- lead_aguardando_equipe: a conversa está com a equipe (human), não foi
-- pausada de propósito (pausa manual, opt-out e encerramento marcam paused) e
-- a ÚLTIMA mensagem é do lead, dita em [@de, @ate) — a janela em que o prazo
-- de espera venceu. Como no sem_resposta, é a janela que faz a regra valer só
-- daqui para frente: espera que venceu antes do tick passado não volta.
-- (subconsultas correlacionadas, e não JOIN LATERAL, porque o analisador do
-- sqlc não enxerga o alias do LATERAL; cada uma resolve por índice em messages)
-- name: ListarConversasComLeadAguardandoEquipeV1 :many
SELECT sqlc.embed(c),
  coalesce((SELECT mm.body FROM messages mm WHERE mm.conversation_id = c.id ORDER BY mm.created_at DESC, mm.id DESC LIMIT 1), '')::text AS ultima_fala,
  coalesce((SELECT mm.transcription FROM messages mm WHERE mm.conversation_id = c.id ORDER BY mm.created_at DESC, mm.id DESC LIMIT 1), '')::text AS ultima_transcricao,
  coalesce((SELECT mm.type FROM messages mm WHERE mm.conversation_id = c.id ORDER BY mm.created_at DESC, mm.id DESC LIMIT 1), '')::text AS ultimo_tipo
FROM conversations c
WHERE c.account_id = @account_id
  AND c.human AND NOT c.paused
  AND (SELECT mm.direction FROM messages mm WHERE mm.conversation_id = c.id ORDER BY mm.created_at DESC, mm.id DESC LIMIT 1) = 'in'
  AND (SELECT mm.created_at FROM messages mm WHERE mm.conversation_id = c.id ORDER BY mm.created_at DESC, mm.id DESC LIMIT 1) >= @de
  AND (SELECT mm.created_at FROM messages mm WHERE mm.conversation_id = c.id ORDER BY mm.created_at DESC, mm.id DESC LIMIT 1) < @ate
ORDER BY c.last_message_at;
