-- Conversas que chegam por um serviço de integração (o Mercado Livre é o
-- primeiro). O cliente é o id dele na plataforma, dentro da conta conectada —
-- o par do índice único idx_conversations_integracao_usuario.

-- name: BuscarIntegracaoContaPorExternoV1 :one
SELECT * FROM integracao_contas
WHERE account_id = @account_id AND integracao = @integracao AND externo_id = @externo_id;

-- name: BuscarIntegracaoContaPorIDV1 :one
SELECT * FROM integracao_contas WHERE id = @id AND account_id = @account_id;

-- name: BuscarConversaIntegracaoV1 :one
SELECT * FROM conversations
WHERE account_id = @account_id AND integracao_conta_id = @integracao_conta_id
  AND integracao_usuario_id = @usuario_id;

-- CriarConversaIntegracaoV1: sem linha devolvida = outra mensagem criou antes
-- (o índice único); quem chama relê. Nasce sem card: só a venda abre card.
-- name: CriarConversaIntegracaoV1 :one
INSERT INTO conversations (account_id, canal, integracao_conta_id, integracao_usuario_id, integracao_usuario,
                           name, funnel, stage)
VALUES (@account_id, @canal, @integracao_conta_id, @usuario_id, @usuario, @name, @funnel, @stage)
ON CONFLICT (integracao_conta_id, integracao_usuario_id) WHERE integracao_conta_id IS NOT NULL DO NOTHING
RETURNING *;

-- AtualizarApelidoDaIntegracaoV1: o apelido que faltou na criação (a
-- plataforma estava fora) entra quando aparece.
-- name: AtualizarApelidoDaIntegracaoV1 :exec
UPDATE conversations SET integracao_usuario = @usuario
WHERE id = @id AND account_id = @account_id AND integracao_usuario = '' AND @usuario::text <> '';

-- ConversaDoFioDaIntegracaoV1: a conversa a que um fio pertence — a resposta
-- dada no site vem do vendedor, e o cliente se acha pelo fio.
-- name: ConversaDoFioDaIntegracaoV1 :one
SELECT c.* FROM conversations c
JOIN integracao_threads t ON t.conversation_id = c.id
WHERE c.account_id = @account_id AND c.integracao_conta_id = @integracao_conta_id
  AND t.tipo = @tipo AND t.externo = @externo
LIMIT 1;

-- name: IntegracaoDaConversaV1 :one
SELECT ic.* FROM integracao_contas ic
JOIN conversations c ON c.integracao_conta_id = ic.id
WHERE c.id = @conversation_id AND c.account_id = @account_id;

-- InserirMensagemIntegracaoV1 grava uma fala que veio da plataforma, com o
-- fio e o que ela cita. O external_id tem o slug na frente: o UNIQUE é global.
-- name: InserirMensagemIntegracaoV1 :one
INSERT INTO messages (account_id, conversation_id, direction, author, type, body, external_id, thread_externo, contexto)
VALUES (@account_id, @conversation_id, @direction, @author, @type, @body, @external_id, @thread_externo, @contexto)
ON CONFLICT (external_id) DO NOTHING
RETURNING *;

-- DefinirThreadDaMensagemV1 marca a resposta que saiu daqui com o fio que ela
-- respondeu.
-- name: DefinirThreadDaMensagemV1 :exec
UPDATE messages SET thread_externo = @thread_externo
WHERE id = @id AND account_id = @account_id;

-- ---------------------------------------------------------------- fios

-- AbrirThreadV1: a fala do cliente abre o fio — ou só atualiza a hora da
-- última fala, se ele já existe. Não reabre o que foi respondido ou
-- encerrado: a pergunta respondida continua respondida. Com reabrir (o fio
-- de várias respostas), o bloqueio cai: o chat da venda bloqueado pelo tempo
-- ou pelo pagamento volta quando o comprador escreve de novo.
-- name: AbrirThreadV1 :exec
INSERT INTO integracao_threads (conversation_id, account_id, tipo, externo, contexto, ultima_entrada_em)
VALUES (@conversation_id, @account_id, @tipo, @externo, @contexto, @em)
ON CONFLICT (conversation_id, tipo, externo) DO UPDATE SET
  ultima_entrada_em = GREATEST(integracao_threads.ultima_entrada_em, EXCLUDED.ultima_entrada_em),
  contexto = CASE WHEN EXCLUDED.contexto <> '{}'::jsonb THEN EXCLUDED.contexto ELSE integracao_threads.contexto END,
  status = CASE WHEN @reabrir::boolean AND integracao_threads.status = 'bloqueada' THEN 'aberta'
                ELSE integracao_threads.status END,
  motivo = CASE WHEN @reabrir::boolean AND integracao_threads.status = 'bloqueada' THEN ''
                ELSE integracao_threads.motivo END;

-- MarcarSaidaDoFioV1: a empresa falou no fio — daqui ou pelo site da
-- plataforma. É o que tira o chat da venda da fila do "espera resposta".
-- name: MarcarSaidaDoFioV1 :exec
UPDATE integracao_threads
SET ultima_saida_em = GREATEST(coalesce(ultima_saida_em, '-infinity'::timestamptz), @em::timestamptz)
WHERE conversation_id = @conversation_id AND account_id = @account_id AND tipo = @tipo AND externo = @externo;

-- ResponderThreadV1: o fio que só aceita uma resposta deixa de esperar.
-- name: ResponderThreadV1 :execrows
UPDATE integracao_threads SET status = 'respondida', respondida_em = now()
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND tipo = @tipo AND externo = @externo AND status = 'aberta';

-- EncerrarThreadV1: a plataforma tirou o fio do ar. Vale mesmo para o fio
-- que a conversa ainda não conhecia (a pergunta banida chega sem texto).
-- name: EncerrarThreadV1 :exec
INSERT INTO integracao_threads (conversation_id, account_id, tipo, externo, status, motivo)
VALUES (@conversation_id, @account_id, @tipo, @externo, @status, @motivo)
ON CONFLICT (conversation_id, tipo, externo) DO UPDATE SET status = EXCLUDED.status, motivo = EXCLUDED.motivo;

-- name: ThreadsDaConversaV1 :many
SELECT * FROM integracao_threads
WHERE conversation_id = @conversation_id AND account_id = @account_id
ORDER BY criada_em, externo;

-- name: ThreadDaConversaV1 :one
SELECT * FROM integracao_threads
WHERE conversation_id = @conversation_id AND account_id = @account_id AND tipo = @tipo AND externo = @externo;

-- UltimaFalaDoFioV1: o que o cliente disse no fio — a pergunta que a IA vai
-- responder.
-- name: UltimaFalaDoFioV1 :one
SELECT body FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND thread_externo = @thread_externo AND direction = 'in'
ORDER BY created_at DESC
LIMIT 1;

-- ThreadsAbertasV1: os fios que esperam resposta, do mais antigo para o mais
-- novo — o primeiro é o que a resposta sem fio escolhido responde.
-- name: ThreadsAbertasV1 :many
SELECT * FROM integracao_threads
WHERE conversation_id = @conversation_id AND account_id = @account_id AND status = 'aberta'
ORDER BY criada_em, externo;

-- ---------------------------------------------------------------- vendas

-- VendaJaVistaV1: a conversa já registrou algum estado desta venda — o
-- primeiro estado abre o card, os seguintes viram nota.
-- name: VendaJaVistaV1 :one
SELECT EXISTS (
  SELECT 1 FROM messages
  WHERE conversation_id = @conversation_id AND account_id = @account_id
    AND external_id LIKE @prefixo::text || '%'
)::boolean AS vista;

-- DefinirCardDaConversaIntegracaoV1 liga o card que a venda abriu. Só se a
-- conversa ainda não tem: duas vendas juntas não trocam o card.
-- name: DefinirCardDaConversaIntegracaoV1 :execrows
UPDATE conversations SET external_lead_id = sqlc.narg('external_lead_id'), funnel = @funnel, stage = @stage
WHERE id = @id AND account_id = @account_id AND external_lead_id IS NULL;

-- TrocarApelidoPeloNomeV1: a conversa nasceu com o apelido (a pergunta não
-- traz nome); o nome real, quando a plataforma manda, toma o lugar — só se
-- ninguém renomeou o lead no painel.
-- name: TrocarApelidoPeloNomeV1 :exec
UPDATE conversations SET name = @nome::text
WHERE id = @id AND account_id = @account_id AND name = integracao_usuario AND @nome::text <> '';
