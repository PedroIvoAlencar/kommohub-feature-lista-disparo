-- Ingestão de WhatsApp: o caminho webhook → conversa → mensagem. É a espinha
-- que torna a v2 dona da entrada — sem ela, quem cria conversas é o v1 legado.

-- TravarChaveConversaV1 serializa o find-or-create de uma conversa dentro da
-- transação: duas mensagens do mesmo número chegando juntas não podem criar
-- duas conversas (não há UNIQUE de telefone no schema de produção — o lock
-- consultivo faz o papel, e solta sozinho no fim da transação).
-- name: TravarChaveConversaV1 :exec
SELECT pg_advisory_xact_lock(hashtextextended(@chave::text, 42));

-- BuscarConversaPorChatV1 acha a conversa pelo chat_id (o JID cru do WhatsApp)
-- — o vínculo mais forte. A mais antiga primeiro, pela mesma doutrina do card:
-- é nela que o histórico está.
--
-- As três buscas desta ingestão olham só conversas do WhatsApp: a conversa do
-- Instagram que ganhou o telefone do lead não pode puxar o WhatsApp dele para
-- dentro dela — a resposta sairia pelo Direct, fora da janela do Instagram.
-- name: BuscarConversaPorChatV1 :one
SELECT * FROM conversations
WHERE account_id = @account_id AND chat_id = @chat_id AND chat_id <> '' AND canal = 'whatsapp'
ORDER BY created_at, id LIMIT 1;

-- BuscarConversaPorTelefoneV1 é o fallback quando o chat_id ainda não casou
-- (conversa criada pelo v1 sem JID, ou formato novo do provedor).
-- name: BuscarConversaPorTelefoneV1 :one
SELECT * FROM conversations
WHERE account_id = @account_id AND phone = @phone AND phone <> '' AND canal = 'whatsapp'
ORDER BY created_at, id LIMIT 1;

-- BuscarConversaPorTelefonesV1 procura pelas grafias do mesmo número (com e
-- sem o nono dígito — account.VariantesDeConversa). O WhatsApp entrega muitos
-- celulares antigos sem o 9, e a conversa pode ter nascido com ele (planilha,
-- digitação): sem esta busca, a primeira mensagem abriria uma segunda conversa.
-- name: BuscarConversaPorTelefonesV1 :one
SELECT * FROM conversations
WHERE account_id = @account_id AND phone = ANY(@fones::text[]) AND phone <> '' AND canal = 'whatsapp'
ORDER BY created_at, id LIMIT 1;

-- CriarConversaV1 grava também funil/etapa: sem eles a conversa nasce invisível
-- para toda regra com condição de etapa (a Revalidar é periódica, e o evento
-- periódico não traz etapa — o motor resolve pelo nome gravado aqui).
-- name: CriarConversaV1 :one
INSERT INTO conversations (account_id, external_lead_id, chat_id, name, phone, funnel, stage)
VALUES (@account_id, sqlc.narg('external_lead_id'), @chat_id, @name, @phone, @funnel, @stage)
RETURNING *;

-- AtualizarEtapaConversaV1 sincroniza funil/etapa da conversa com o que o card
-- mostra no CRM. Só escreve quando há o que mudar, para não tocar linha à toa.
-- name: AtualizarEtapaConversaV1 :exec
UPDATE conversations SET funnel = @funnel, stage = @stage
WHERE id = @id AND account_id = @account_id
  AND (funnel IS DISTINCT FROM @funnel OR stage IS DISTINCT FROM @stage);

-- RegistrarEntradaConversaV1 é o efeito de uma mensagem recebida sobre a
-- conversa: acorda o inbox (last_message_at ordena a lista) e soma o não-lido.
-- name: RegistrarEntradaConversaV1 :exec
UPDATE conversations SET last_message_at = now(), unread = unread + 1
WHERE id = @id AND account_id = @account_id;

-- AtualizarChatConversaV1 preenche o vínculo que faltava: conversa achada por
-- telefone ganha o chat_id do provedor; nome vazio ganha o nome do contato.
-- name: AtualizarChatConversaV1 :exec
UPDATE conversations SET
  chat_id = CASE WHEN chat_id = '' THEN @chat_id ELSE chat_id END,
  name    = CASE WHEN name = ''    THEN @name    ELSE name    END
WHERE id = @id AND account_id = @account_id;

-- MarcarEventoProcessadoV1 fecha o ciclo do webhook_event: o que ficar com
-- processed = false é retrabalho visível para um reprocessador futuro.
-- name: MarcarEventoProcessadoV1 :exec
UPDATE webhook_events SET processed = true
WHERE account_id = @account_id AND source = @source AND external_id = @external_id;

-- UltimaMensagemDaConversaV1 sustenta o debounce do turno de IA: o turno só
-- roda se a mensagem que o disparou ainda for a última — chegou outra no meio,
-- quem responde é o turno dela.
-- name: UltimaMensagemDaConversaV1 :one
SELECT * FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
ORDER BY created_at DESC, id DESC LIMIT 1;

-- UltimasMensagensDaConversaV1 é a mesma leitura com folga: o turno precisa
-- olhar ATRÁS das falas automáticas do canal para achar a do lead.
-- name: UltimasMensagensDaConversaV1 :many
SELECT * FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
ORDER BY created_at DESC, id DESC LIMIT @limite;

-- ContarConversasComAMesmaFalaNossaV1 diz em quantas OUTRAS conversas da conta
-- a mesma fala saiu do nosso lado por fora da plataforma (celular ou canal do
-- Kommo) desde @desde. É o rastro do Salesbot: o mesmo texto, letra por letra,
-- em conversa atrás de conversa — coisa que uma pessoa atendendo não faz.
--
-- A comparação ignora caixa, espaços e links (o Kommo encurta cada link por
-- lead) e olha só o começo da fala, onde o texto do robô é fixo. Fala curta não
-- entra: "bom dia, tudo bem?" se repete entre atendentes de verdade. A
-- normalização mora aqui, uma vez para os dois lados, para não divergir.
--
-- O filtro por conversations.last_message_at deixa o plano no índice da conta
-- e no (conversation_id, created_at) de messages — messages não tem índice
-- por conta.
-- name: ContarConversasComAMesmaFalaNossaV1 :one
WITH alvo AS (
  SELECT left(btrim(regexp_replace(regexp_replace(lower(@texto::text),
           'https?://[^[:space:]]+', ' ', 'g'), '[[:space:]]+', ' ', 'g')), 80) AS chave
)
SELECT count(DISTINCT m.conversation_id)::int
FROM alvo
JOIN conversations c ON c.account_id = @account_id
JOIN messages m ON m.conversation_id = c.id
WHERE length(alvo.chave) >= 40
  AND c.id <> @conversation_id
  AND c.last_message_at >= @desde::timestamptz
  AND m.account_id = @account_id
  AND m.created_at >= @desde::timestamptz
  AND m.direction = 'out' AND m.author = 'human'
  AND left(btrim(regexp_replace(regexp_replace(lower(m.body),
        'https?://[^[:space:]]+', ' ', 'g'), '[[:space:]]+', ' ', 'g')), 80) = alvo.chave;

-- BuscarConversaPorLeadExternoV1 resolve a conversa de um evento do Kommo (que
-- só conhece o id do card). A mais antiga primeiro — a doutrina do card.
-- name: BuscarConversaPorLeadExternoV1 :one
SELECT * FROM conversations
WHERE account_id = @account_id AND external_lead_id = @external_lead_id
ORDER BY created_at, id LIMIT 1;

-- InserirMensagemEntradaV1 grava a mensagem vinda do provedor UMA única vez:
-- external_id tem UNIQUE global no schema de produção, então o ON CONFLICT é a
-- idempotência à prova de corrida — reentrega simultânea não duplica nem erra.
-- Devolve a linha quando inseriu; nada quando o id já existia.
-- name: InserirMensagemEntradaV1 :one
-- transcription vai junto do insert, não como UPDATE depois: a mensagem só
-- entra no histórico da IA quando body OU transcription têm texto (ver
-- historicoParaLLM), e o turno que reage a este webhook lê a linha logo em
-- seguida — gravar depois seria tarde para ESTE turno enxergar o áudio.
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id,
                      transcription, media_key, media_mime, duration_seconds, media_name)
VALUES (@account_id, @conversation_id, @direction, @author, @type, @body, @external_id,
        @transcription, @media_key, @media_mime, @duration_seconds, @media_name)
ON CONFLICT (external_id) DO NOTHING
RETURNING *;

-- PrimeiraMensagemDaConversaV1 é quando a conversa REALMENTE começou. Difere de
-- conversations.created_at para tudo que veio do v1: lá a linha nasceu no corte,
-- muito depois das mensagens. Usar a data errada como referência barrava data
-- legítima extraída da conversa.
-- name: PrimeiraMensagemDaConversaV1 :one
SELECT created_at FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
ORDER BY created_at
LIMIT 1;

-- DefinirIDExternoDaMensagemV1 carimba na mensagem já gravada o id que o
-- provedor devolveu no envio. É o que permite reconhecer o eco: a mesma
-- mensagem volta pelo webhook segundos depois, e sem o id ela entra de novo
-- como se fosse um humano tendo escrito — o que assume a conversa e cala a IA.
-- name: DefinirIDExternoDaMensagemV1 :exec
UPDATE messages SET external_id = @external_id
WHERE id = @id AND account_id = @account_id AND external_id IS NULL;

-- AdotarEcoDaIAV1 é a rede para o caso de o eco chegar ANTES de o carimbo
-- acima acontecer, ou de o provedor devolver um id diferente do que ele mesmo
-- publica no webhook. Em vez de inserir uma mensagem nova, adota o eco na linha
-- que a IA já gravou: mesmo texto, mesma conversa, poucos minutos atrás e ainda
-- sem id. Devolve a linha adotada — nenhuma linha significa que não era eco.
-- name: AdotarEcoDaIAV1 :one
UPDATE messages SET external_id = @external_id
WHERE id = (
  SELECT m.id FROM messages m
   WHERE m.conversation_id = @conversation_id
     AND m.account_id = @account_id
     AND m.direction = 'out'
     AND m.author = 'ai'
     AND m.external_id IS NULL
     AND btrim(m.body) = btrim(@body::text)
     AND m.created_at > now() - interval '10 minutes'
   ORDER BY m.created_at DESC
   LIMIT 1)
RETURNING *;

-- ListarAudiosSemTranscricaoV1 acha as notas de voz que entraram sem
-- transcrição — a matéria-prima do reprocessamento retroativo (o download da
-- mídia falhava e o áudio ficava mudo para a IA). Só mensagens do lead: as
-- nossas não alimentam o contexto por transcrição.
-- name: ListarAudiosSemTranscricaoV1 :many
SELECT m.id, m.conversation_id, m.external_id
FROM messages m
WHERE m.account_id = @account_id AND m.direction = 'in' AND m.type = 'audio'
  AND coalesce(m.transcription, '') = '' AND m.external_id IS NOT NULL
  AND m.created_at >= @desde
ORDER BY m.created_at DESC
LIMIT @lim;

-- AtualizarTranscricaoV1 grava o que o lote retroativo achou. A mídia entra
-- junto porque o lote baixa o áudio de qualquer jeito para transcrever: guardar
-- o arquivo na mesma passada é o que torna tocável o áudio antigo. O COALESCE
-- protege o que já existe — um lote que não conseguiu guardar não pode apagar a
-- chave de quem já tinha.
-- name: AtualizarTranscricaoV1 :exec
UPDATE messages SET transcription = @transcription,
                    media_key = CASE WHEN @media_key::text <> '' THEN @media_key ELSE media_key END,
                    media_mime = CASE WHEN @media_mime::text <> '' THEN @media_mime ELSE media_mime END,
                    duration_seconds = CASE WHEN @duration_seconds::int > 0 THEN @duration_seconds ELSE duration_seconds END
WHERE id = @id AND account_id = @account_id;

-- GuardarMidiaDaMensagemV1 põe na mensagem o arquivo que o lead mandou, depois
-- de baixado e guardado em segundo plano: a chave no bucket passa a valer, e o
-- link do provedor (que expira) sai. O nome não muda: é o que o lead mandou,
-- ou nenhum — um "arquivo.jpg" inventado só serviria de ruído na thread e no
-- histórico da IA. Só se a mensagem ainda espera o arquivo — e não foi
-- anonimizada no meio do download: aí nenhuma linha muda e quem chamou apaga
-- o arquivo do bucket.
-- name: GuardarMidiaDaMensagemV1 :execrows
UPDATE messages
   SET media_key = @media_key, media_mime = @media_mime, media_url = ''
 WHERE id = @id AND account_id = @account_id AND media_key = ''
   AND body <> '[conteúdo removido a pedido do titular]';
