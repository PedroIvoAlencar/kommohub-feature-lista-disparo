-- WhatsApp (uazapi) e uso — leitura e ações sobre o espelho local.

-- name: BuscarInstanciaWhatsappV1 :one
SELECT * FROM whatsapp_instances WHERE account_id = @account_id
ORDER BY created_at DESC LIMIT 1;

-- MarcarWhatsappDesconectadoV1 desliga a sessão no espelho local. O corte real
-- na uazapi é responsabilidade do adapter (fase 2); aqui refletimos o estado.
-- name: MarcarWhatsappDesconectadoV1 :execrows
UPDATE whatsapp_instances SET status = 'disconnected', connected_at = NULL
WHERE account_id = @account_id;

-- MetricasUsoV1 soma o que o v1 tem de custo: os tokens acumulados por conversa
-- no período. Não há custo em centavos nem quebra por modelo no schema de
-- produção (a v1 mostra traço nisso — lacunas 06/08).
-- name: MetricasUsoV1 :one
SELECT coalesce(sum(cost_tokens), 0)::bigint AS tokens
FROM conversations
WHERE account_id = @account_id
  AND last_message_at >= @desde AND last_message_at <= @ate;

-- ---- espelho da instância (connect/scan/disconnect) ----
-- whatsapp_instances não tem UNIQUE(account_id); o padrão é buscar a mais
-- recente e o handler decidir entre inserir e atualizar, como no import.

-- name: InserirInstanciaWhatsappV1 :one
INSERT INTO whatsapp_instances (account_id, name, status, phone)
VALUES (@account_id, @name, @status, @phone)
RETURNING *;

-- name: AtualizarInstanciaWhatsappV1 :exec
UPDATE whatsapp_instances SET status = @status, phone = @phone,
  connected_at = CASE WHEN @status = 'connected' THEN now() ELSE connected_at END
WHERE id = @id AND account_id = @account_id;

-- ---- envio pelo painel (SendMessage) ----

-- name: InserirMensagemV1 :one
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id)
VALUES (@account_id, @conversation_id, @direction, @author, @type, @body, sqlc.narg('external_id'))
RETURNING *;

-- InserirMensagemDeMidiaV1 é o envio que carrega arquivo: a nota de voz gravada
-- no painel. Guarda a CHAVE no bucket, nunca a URL — a URL é assinada na
-- leitura e expira; guardá-la deixaria a thread com um link morto amanhã.
-- name: InserirMensagemDeMidiaV1 :one
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id,
                      media_key, media_mime, duration_seconds)
VALUES (@account_id, @conversation_id, @direction, @author, @type, @body, sqlc.narg('external_id'),
        @media_key, @media_mime, @duration_seconds)
RETURNING *;

-- InserirAnexoDoPainelV1 grava cada parte de um envio de anexos pelo painel —
-- o arquivo, ou no Instagram o texto que vai antes dele. A chave do envio mora
-- em idempotencia; o external_id é o id do provedor, que é por onde o eco da
-- Meta acha a mensagem.
--
-- O ON CONFLICT é a corrida com esse eco: a Meta baixa o arquivo antes de
-- responder ao envio, e o eco pode chegar, esperar e ser gravado primeiro,
-- com o mesmo id. Em vez de falhar — o envio deu certo —, a linha do painel
-- assume a do eco, que vira o que o painel mandou: com a chave no bucket e o
-- nome, sem a URL do CDN.
-- name: InserirAnexoDoPainelV1 :one
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id,
                      media_key, media_mime, media_name, idempotencia)
VALUES (@account_id, @conversation_id, 'out', 'human', @type, @body, sqlc.narg('external_id'),
        @media_key, @media_mime, @media_name, @idempotencia)
ON CONFLICT (external_id) DO UPDATE
   SET type = EXCLUDED.type, body = EXCLUDED.body, author = 'human',
       media_key = EXCLUDED.media_key, media_mime = EXCLUDED.media_mime,
       media_name = EXCLUDED.media_name, idempotencia = EXCLUDED.idempotencia, media_url = ''
 WHERE messages.account_id = EXCLUDED.account_id AND messages.conversation_id = EXCLUDED.conversation_id
RETURNING *;

-- ListarEnvioPorIdempotenciaV1 é o reenvio de um envio de anexos: o que já
-- saiu com a chave, na ordem em que saiu. A chave chega validada (letras,
-- números e hífen), então não carrega curinga do LIKE.
-- name: ListarEnvioPorIdempotenciaV1 :many
SELECT * FROM messages
WHERE account_id = @account_id AND conversation_id = @conversation_id
  AND idempotencia LIKE @chave::text || ':%'
ORDER BY created_at, id;

-- BuscarMensagemPorExternoV1 sustenta a idempotência do envio: reenvio com a
-- mesma chave devolve a mensagem já gravada em vez de mandar de novo.
-- name: BuscarMensagemPorExternoV1 :one
SELECT * FROM messages
WHERE account_id = @account_id AND conversation_id = @conversation_id AND external_id = @external_id
LIMIT 1;

-- name: TocarConversaV1 :exec
UPDATE conversations SET last_message_at = now() WHERE id = @id AND account_id = @account_id;

-- ---- vários números por conta ----
--
-- O token de CADA número mora em whatsapp_instances.token_ref, cifrado. A URL
-- do servidor e o admin token seguem em credentials, por conta: são do
-- SERVIDOR uazapi, e um servidor atende N instâncias.

-- name: ListarInstanciasWhatsappV1 :many
SELECT * FROM whatsapp_instances WHERE account_id = @account_id ORDER BY created_at;

-- name: BuscarInstanciaPorIDV1 :one
SELECT * FROM whatsapp_instances WHERE id = @id AND account_id = @account_id;

-- Não existe "buscar instância pelo token" em SQL: o token_ref é cifrado com
-- AES-GCM e nonce aleatório, então o MESMO token gera bytes diferentes a cada
-- gravação. O roteamento de entrada lista as instâncias da conta (são poucas) e
-- compara os tokens já decifrados — ver instanciaDoToken.

-- name: CriarInstanciaComTokenV1 :one
INSERT INTO whatsapp_instances (account_id, name, token_ref, status, phone)
VALUES (@account_id, @name, @token_ref, @status, @phone)
RETURNING *;

-- name: AtualizarTokenInstanciaV1 :exec
UPDATE whatsapp_instances SET token_ref = @token_ref WHERE id = @id AND account_id = @account_id;

-- name: ApagarInstanciaV1 :execrows
DELETE FROM whatsapp_instances WHERE id = @id AND account_id = @account_id;

-- ---- de qual número veio a conversa ----

-- VincularConversaAInstanciaV1 é idempotente de propósito: a ingestão chama a
-- cada mensagem, e o vínculo só muda se o lead migrar de número (raro, mas
-- acontece quando o time reaponta um chat).
-- name: VincularConversaAInstanciaV1 :exec
INSERT INTO conversation_instances (conversation_id, instance_id)
VALUES (@conversation_id, @instance_id)
ON CONFLICT (conversation_id) DO UPDATE SET instance_id = EXCLUDED.instance_id;

-- InstanciaDaConversaV1 responde "por qual número eu falo com este lead". Sem
-- linha (toda a base da época do número único) o chamador cai no principal.
-- name: InstanciaDaConversaV1 :one
SELECT wi.* FROM conversation_instances ci
JOIN whatsapp_instances wi ON wi.id = ci.instance_id
WHERE ci.conversation_id = @conversation_id AND wi.account_id = @account_id;

-- ---- configuração por número ----

-- ConfigDoNumeroV1 devolve a config do número, criando-a com os padrões se
-- ainda não existir. Ausência de linha é o estado normal (nenhum número nasce
-- configurado), e devolver "não achei" obrigaria todo chamador a repetir o
-- mesmo tratamento.
-- name: ConfigDoNumeroV1 :one
INSERT INTO whatsapp_instance_settings (instance_id) VALUES (@instance_id)
ON CONFLICT (instance_id) DO UPDATE SET instance_id = whatsapp_instance_settings.instance_id
RETURNING *;

-- name: SalvarConfigDoNumeroV1 :one
INSERT INTO whatsapp_instance_settings (instance_id, ai_enabled, source_label, updated_at)
VALUES (@instance_id, @ai_enabled, @source_label, now())
ON CONFLICT (instance_id) DO UPDATE
SET ai_enabled = EXCLUDED.ai_enabled, source_label = EXCLUDED.source_label, updated_at = now()
RETURNING *;

-- ListarConfigsDosNumerosV1 traz a config de todos os números da conta numa
-- consulta — a tela lista os números e não pode fazer uma ida ao banco por
-- linha.
-- name: ListarConfigsDosNumerosV1 :many
SELECT s.* FROM whatsapp_instance_settings s
JOIN whatsapp_instances i ON i.id = s.instance_id
WHERE i.account_id = @account_id;

-- IADoNumeroDaConversaV1 responde "a IA atende nesta conversa?" olhando o
-- número por onde ela entrou. Sem vínculo ou sem config, a resposta é sim — é o
-- comportamento de quem nunca configurou nada.
-- name: IADoNumeroDaConversaV1 :one
SELECT coalesce(s.ai_enabled, true)::boolean AS ai_enabled,
       coalesce(s.source_label, '')::text AS source_label
FROM conversation_instances ci
JOIN whatsapp_instances i ON i.id = ci.instance_id
LEFT JOIN whatsapp_instance_settings s ON s.instance_id = i.id
WHERE ci.conversation_id = @conversation_id AND i.account_id = @account_id
UNION ALL
-- A conversa do Instagram segue a conta do Instagram por onde o lead escreveu.
SELECT ig.ia_ativa, ig.fonte
FROM conversations c
JOIN instagram_contas ig ON ig.id = c.instagram_conta_id
WHERE c.id = @conversation_id AND c.account_id = @account_id AND c.canal = 'instagram'
UNION ALL
-- A de integração segue a conta conectada na plataforma, cujos interruptores
-- nascem DESLIGADOS. Aqui basta um dos dois estar ligado; qual vale para a
-- resposta (o público ou o privado) o turno decide pelo fio que vai responder.
SELECT ic.ia_ativa OR ic.ia_em_publico, ic.fonte
FROM conversations c
JOIN integracao_contas ic ON ic.id = c.integracao_conta_id
WHERE c.id = @conversation_id AND c.account_id = @account_id
LIMIT 1;

-- InserirMensagemDeAudioDaIAV1 grava a nota de voz SINTETIZADA do agente. Não
-- reusa a query do painel porque esta carrega transcription: o texto que virou
-- áudio precisa continuar legível — para o histórico do LLM no turno seguinte
-- e para o operador na thread — e o external_id do provedor entra já na
-- inserção, para o eco do webhook casar (áudio não tem body para a adoção por
-- texto cobrir).
-- name: InserirMensagemDeAudioDaIAV1 :one
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, transcription, media_key, media_mime, duration_seconds, external_id)
VALUES (@account_id, @conversation_id, 'out', 'ai', 'audio', '', @transcription, @media_key, @media_mime, @duration_seconds, @external_id)
RETURNING id;
