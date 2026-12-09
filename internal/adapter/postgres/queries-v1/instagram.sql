-- Contas do Instagram conectadas (migration 019).

-- GuardarInstagramContaV1 conecta — ou reconecta — a conta. Reconectar a mesma
-- conta do Instagram reaproveita a linha: as conversas dela voltam a responder.
-- name: GuardarInstagramContaV1 :one
INSERT INTO instagram_contas (account_id, ig_user_id, usuario, nome, token_ref, token_expira_em, token_renovado_em, status, conectada_em)
VALUES (@account_id, @ig_user_id, @usuario, @nome, @token_ref, sqlc.narg('token_expira_em'), @agora, 'conectada', @agora)
ON CONFLICT (account_id, ig_user_id) DO UPDATE SET
  usuario = excluded.usuario, nome = excluded.nome, token_ref = excluded.token_ref,
  token_expira_em = excluded.token_expira_em, token_renovado_em = excluded.token_renovado_em,
  status = 'conectada', conectada_em = excluded.conectada_em
RETURNING *;

-- name: ListarInstagramContasV1 :many
SELECT * FROM instagram_contas WHERE account_id = @account_id ORDER BY conectada_em, id;

-- name: BuscarInstagramContaV1 :one
SELECT * FROM instagram_contas WHERE id = @id AND account_id = @account_id;

-- name: BuscarInstagramContaPorIGV1 :one
SELECT * FROM instagram_contas WHERE account_id = @account_id AND ig_user_id = @ig_user_id;

-- name: AjustarInstagramContaV1 :one
UPDATE instagram_contas SET
  ia_ativa = coalesce(sqlc.narg('ia_ativa'), ia_ativa),
  fonte = coalesce(sqlc.narg('fonte'), fonte),
  aviso_automatico = coalesce(sqlc.narg('aviso_automatico'), aviso_automatico)
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- DesconectarInstagramContaV1 apaga o token mas guarda a linha: é ela que liga
-- as conversas à conta, e reconectar as retoma.
-- name: DesconectarInstagramContaV1 :execrows
UPDATE instagram_contas SET status = 'desconectada', token_ref = '', token_expira_em = NULL
WHERE id = @id AND account_id = @account_id;

-- InstagramContasParaRenovarV1: o token dura 60 dias e só renova depois de 24
-- horas de vida. Cross-tenant de propósito: é o tick.
-- name: InstagramContasParaRenovarV1 :many
SELECT * FROM instagram_contas
WHERE status = 'conectada' AND token_ref <> ''
  AND coalesce(token_renovado_em, conectada_em) < @renovar_antes_de;

-- name: RenovarTokenInstagramV1 :exec
UPDATE instagram_contas SET token_ref = @token_ref, token_expira_em = sqlc.narg('token_expira_em'), token_renovado_em = @agora
WHERE id = @id;

-- ExpirarInstagramContaV1: sem linha afetada = já estava expirada, e a equipe
-- já foi avisada.
-- name: ExpirarInstagramContaV1 :execrows
UPDATE instagram_contas SET status = 'expirada' WHERE id = @id AND status = 'conectada';

-- ---------------------------------------------------------------- conversas

-- BuscarConversaInstagramV1: o lead do Instagram é o IGSID dentro da conta do
-- Instagram — o mesmo par do índice único.
-- name: BuscarConversaInstagramV1 :one
SELECT * FROM conversations
WHERE account_id = @account_id AND canal = 'instagram'
  AND instagram_conta_id = @instagram_conta_id AND instagram_usuario_id = @igsid;

-- CriarConversaInstagramV1: sem linha devolvida = outra mensagem criou antes
-- (o índice único); quem chama relê.
-- name: CriarConversaInstagramV1 :one
INSERT INTO conversations (account_id, canal, instagram_conta_id, instagram_usuario_id, instagram_usuario, instagram_foto,
                           instagram_perfil_em, name, external_lead_id, funnel, stage)
VALUES (@account_id, 'instagram', @instagram_conta_id, @igsid, @usuario, @foto,
        @agora, @name, sqlc.narg('external_lead_id'), @funnel, @stage)
ON CONFLICT (instagram_conta_id, instagram_usuario_id) WHERE canal = 'instagram' DO NOTHING
RETURNING *;

-- DefinirAnuncioDaConversaV1: a primeira origem vale — o lead que voltou por
-- outro anúncio continua atribuído ao que o trouxe.
-- name: DefinirAnuncioDaConversaV1 :execrows
UPDATE conversations SET anuncio_id = @anuncio_id, anuncio_titulo = @anuncio_titulo
WHERE id = @id AND account_id = @account_id AND anuncio_id = '';

-- DefinirTelefoneDaConversaV1: o telefone que o lead do Instagram informou. Só
-- preenche vazio: não troca o número de ninguém por uma frase da conversa.
-- name: DefinirTelefoneDaConversaV1 :execrows
UPDATE conversations SET phone = @phone WHERE id = @id AND account_id = @account_id AND phone = '';

-- InstagramDaConversaV1: a conta do Instagram por onde a conversa fala.
-- name: InstagramDaConversaV1 :one
SELECT ig.* FROM instagram_contas ig
JOIN conversations c ON c.instagram_conta_id = ig.id
WHERE c.id = @conversation_id AND c.account_id = @account_id;

-- UltimaSaidaDaConversaV1: quem falou por último do nosso lado, e quando —
-- decide se a IA precisa se identificar de novo.
-- name: UltimaSaidaDaConversaV1 :one
SELECT author, created_at FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND direction = 'out' AND author IN ('ai', 'human')
ORDER BY created_at DESC
LIMIT 1;

-- InserirMensagemInstagramV1 é o InserirMensagemEntradaV1 com o endereço da
-- mídia: foto e vídeo do Direct chegam como URL da Meta, não como arquivo.
-- name: InserirMensagemInstagramV1 :one
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id,
                      media_url, transcription, media_key, media_mime, duration_seconds)
VALUES (@account_id, @conversation_id, @direction, @author, @type, @body, @external_id,
        @media_url, @transcription, @media_key, @media_mime, @duration_seconds)
ON CONFLICT (external_id) DO NOTHING
RETURNING *;

-- DefinirCardDaConversaInstagramV1 liga o card à conversa que nasceu de um
-- comentário. Só se ainda não tem: duas mensagens juntas não trocam o card.
-- name: DefinirCardDaConversaInstagramV1 :execrows
UPDATE conversations SET external_lead_id = sqlc.narg('external_lead_id'), funnel = @funnel, stage = @stage
WHERE id = @id AND account_id = @account_id AND external_lead_id IS NULL;

-- EcoDeEnvioDoPainelV1 diz se o eco é de uma mensagem que a equipe mandou
-- pelo painel. Essa mensagem guarda no external_id a chave de idempotência (é
-- ela que impede o reenvio duplicado), não o id da Meta — então o eco não a
-- acha pelo id e se reconhece pelo texto: mesma conversa, mesma fala, há
-- poucos minutos. A janela é curta porque o eco chega em segundos; fora dela,
-- o mesmo texto é alguém respondendo pelo app do Instagram.
-- name: EcoDeEnvioDoPainelV1 :one
SELECT EXISTS (
  SELECT 1 FROM messages m
   WHERE m.conversation_id = @conversation_id
     AND m.account_id = @account_id
     AND m.external_id LIKE 'idem:%' -- só o painel grava a chave de idempotência
     AND btrim(m.body) = btrim(@body::text)
     AND m.created_at > now() - interval '2 minutes'
)::boolean AS nossa;
