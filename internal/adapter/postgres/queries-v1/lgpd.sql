-- LGPD: apagar ou anonimizar os dados de uma conversa.
--
-- São operações destrutivas e definitivas. Cada uma é escopo de conta e de
-- conversa — nunca varre a conta inteira.

-- ContarMidiaDaConversaV1 conta as mensagens com mídia antes de anonimizar,
-- para a resposta poder dizer quantas mídias foram removidas.
-- name: ContarMidiaDaConversaV1 :one
SELECT count(*) FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND (media_url <> '' OR media_key <> '');

-- ListarChavesDeMidiaDaConversaV1 é lida ANTES de apagar: o titular pediu para
-- sumir, e zerar a coluna sem tirar o arquivo do bucket deixaria a nota de voz
-- dele guardada com a linha apontando para lugar nenhum — o pior dos dois
-- mundos, porque ninguém mais saberia que ela está lá.
-- name: ListarChavesDeMidiaDaConversaV1 :many
SELECT media_key FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id AND media_key <> '';

-- AnonimizarMensagensV1 limpa também o nome do arquivo: "RG-Joao.pdf" é dado
-- pessoal tanto quanto o conteúdo.
-- name: AnonimizarMensagensV1 :execrows
UPDATE messages SET body = '[conteúdo removido a pedido do titular]',
                    media_url = '', media_key = '', media_mime = '', duration_seconds = 0,
                    transcription = '', media_name = ''
WHERE conversation_id = @conversation_id AND account_id = @account_id;

-- AnonimizarConversaV1 tira da conversa tudo o que identifica a pessoa: nome,
-- telefone, e-mail e, no Instagram, o @, a foto e o IGSID; numa integração, o
-- apelido e o id da pessoa na plataforma. Os ids não ficam vazios porque o
-- índice único da conta conectada bateria na segunda conversa anonimizada —
-- viram um marcador que não casa com ninguém.
-- name: AnonimizarConversaV1 :exec
UPDATE conversations SET name = '[titular removido]', phone = '', email = '',
  instagram_usuario = '', instagram_foto = '',
  instagram_usuario_id = CASE WHEN canal = 'instagram' THEN 'removido:' || id::text ELSE instagram_usuario_id END,
  integracao_usuario = '',
  integracao_usuario_id = CASE WHEN integracao_conta_id IS NOT NULL THEN 'removido:' || id::text ELSE integracao_usuario_id END
WHERE id = @id AND account_id = @account_id;

-- name: ApagarResumosDaConversaV1 :execrows
DELETE FROM summaries WHERE conversation_id = @conversation_id AND account_id = @account_id;

-- name: ApagarMensagensDaConversaV1 :execrows
DELETE FROM messages WHERE conversation_id = @conversation_id AND account_id = @account_id;

-- name: ApagarEnrollmentsDaConversaV1 :exec
DELETE FROM followup_enrollments WHERE conversation_id = @conversation_id AND account_id = @account_id;

-- name: ApagarConversaV1 :execrows
DELETE FROM conversations WHERE id = @id AND account_id = @account_id;

-- ApagarLinhasDeImportacaoDaConversaV1: a linha da planilha é dado do titular
-- (nome, telefone, campos). Apagar ou anonimizar a conversa sem ela deixaria a
-- pessoa inteira guardada no relatório da importação — a FK só solta o
-- vínculo. Pelo vínculo E pelo telefone: se uma conversa anterior do mesmo
-- número foi removida, as linhas dela ficaram com conversation_id nulo. (O
-- rascunho não executado ainda não tem telefone; ele some ao expirar.)
-- name: ApagarLinhasDeImportacaoDaConversaV1 :execrows
DELETE FROM lead_import_rows
WHERE account_id = @account_id
  AND (conversation_id = @conversation_id OR (phone <> '' AND phone = ANY(@fones::text[])));

-- ApagarEnviosDaConversaV1: o texto das mensagens automáticas (enviadas ou na
-- fila) é do titular — some junto com o resto.
-- name: ApagarEnviosDaConversaV1 :exec
DELETE FROM envios_automaticos WHERE account_id = @account_id AND conversation_id = @conversation_id;
