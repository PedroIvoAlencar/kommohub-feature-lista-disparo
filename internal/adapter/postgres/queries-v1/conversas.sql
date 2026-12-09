-- Conversas e mensagens contra o schema de produção.
--
-- A v1 devolve a lista inteira e filtra no cliente (lacuna 17 do plano). Com
-- 1.700 conversas e 27.562 mensagens isso é insustentável, então tudo aqui
-- pagina e filtra no banco, apoiado nos índices que já existem:
--   idx_conversations_account (account_id, last_message_at DESC)
--   idx_messages_conversation (conversation_id, created_at)
--
-- Nota sobre os filtros de funil e etapa: o contrato os tipa como UUID, mas
-- produção guarda `funnel` e `stage` como TEXTO livre. Filtrar por id é
-- impossível aqui; a etapa entra por rótulo (@stage_label).

-- name: ListarConversasV1 :many
SELECT
    c.*,
    -- COALESCE porque a conversa pode não ter mensagem nenhuma ainda (recém
    -- criada, ou remapeada de @lid): a subquery devolve NULL, e o sqlc tipa a
    -- coluna como string não-anulável — sem o COALESCE, o scan de NULL derruba
    -- a listagem INTEIRA da conta com "cannot scan NULL into *string".
    COALESCE((
        SELECT m.body FROM messages m
        WHERE m.conversation_id = c.id
        ORDER BY m.created_at DESC LIMIT 1
    ), '')::text AS ultima_mensagem,
    COALESCE((
        SELECT m.author FROM messages m
        WHERE m.conversation_id = c.id
        ORDER BY m.created_at DESC LIMIT 1
    ), '')::text AS ultimo_autor,
    -- O nome de quem responde pelo lead vem junto da linha: resolver um a um
    -- seria uma consulta por conversa a cada abertura da lista.
    COALESCE((
        SELECT u.name FROM users u WHERE u.id = c.assignee_user_id
    ), '')::text AS responsavel_nome,
    EXISTS (SELECT 1 FROM imported_leads li
            WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL) AS aguardando_primeiro_contato,
    -- Fora do WhatsApp a origem é o próprio canal (instagram, mercadolivre).
    CASE WHEN c.canal <> 'whatsapp' THEN c.canal
         ELSE coalesce((SELECT li.origin FROM imported_leads li WHERE li.conversation_id = c.id), 'whatsapp')
    END::text AS origem,
    uf.ultima_fala_do_lead
FROM conversations c
-- A janela do Instagram conta da última fala do lead. Só lá: no WhatsApp não
-- há janela, e a busca ficaria de graça em toda linha.
LEFT JOIN LATERAL (
    SELECT m.created_at AS ultima_fala_do_lead FROM messages m
    WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment'
    ORDER BY m.created_at DESC LIMIT 1
) uf ON c.canal = 'instagram'
WHERE c.account_id = @account_id
  AND (@busca::text = '' OR c.name ILIKE '%' || @busca || '%' OR c.phone ILIKE '%' || @busca || '%'
       OR c.instagram_usuario ILIKE '%' || ltrim(@busca, '@') || '%'
       OR c.integracao_usuario ILIKE '%' || @busca || '%')
  -- O canal filtra no banco (lacuna 17): vazio traz todos.
  AND (@canal::text = '' OR c.canal = @canal)
  -- O filtro compara contra o status DERIVADO, não contra a coluna. Pausar grava
  -- só `paused`, então "IA pausada" nunca casava nada e "IA" trazia as pausadas
  -- junto. A expressão espelha conversa.StatusDaConversa — as duas precisam
  -- concordar, e é por isso que a ordem dos ramos é a mesma: humano vence a
  -- pausa, a pausa vence o status gravado.
  AND (cardinality(@status::text[]) = 0 OR
       (CASE WHEN c.human THEN 'human'
             WHEN c.paused THEN 'paused'
             WHEN c.status = '' THEN 'ia'
             ELSE c.status END) = ANY(@status::text[]))
  AND (@stage_label::text = '' OR c.stage = @stage_label)
  -- As datas vêm com uma flag em vez de NULL: o sqlc tipa o parâmetro como
  -- time.Time não-anulável, e o zero de Go (ano 1) faria o filtro de "até"
  -- excluir tudo em silêncio.
  AND (NOT @filtrar_desde::boolean OR c.last_message_at >= @desde)
  AND (NOT @filtrar_ate::boolean OR c.last_message_at <= @ate)
  -- O responsável é a carteira de cada pessoa. A flag existe pela mesma razão
  -- das datas: o sqlc tipa o uuid como não-anulável, e o uuid zero casaria com
  -- nada em silêncio em vez de significar "sem filtro".
  AND (NOT @filtrar_responsavel::boolean OR c.assignee_user_id = @responsavel)
  AND (NOT @so_sem_responsavel::boolean OR c.assignee_user_id IS NULL)
  AND (NOT @so_nao_lidas::boolean OR c.unread > 0)
  -- Importados que ainda não escreveram: o inbox os esconde por padrão (seriam
  -- mil conversas vazias no topo), e o quadro os mostra. Flag + valor pelo
  -- mesmo motivo das datas.
  AND (NOT @filtrar_importados::boolean OR
       EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL) = @so_importados::boolean)
ORDER BY c.last_message_at DESC
LIMIT @lim OFFSET @deslocamento;

-- name: ContarConversasV1 :one
SELECT count(*) AS total, coalesce(sum(unread), 0)::bigint AS nao_lidas
FROM conversations c
WHERE c.account_id = @account_id
  AND (@busca::text = '' OR c.name ILIKE '%' || @busca || '%' OR c.phone ILIKE '%' || @busca || '%'
       OR c.instagram_usuario ILIKE '%' || ltrim(@busca, '@') || '%'
       OR c.integracao_usuario ILIKE '%' || @busca || '%')
  -- O canal filtra no banco (lacuna 17): vazio traz todos.
  AND (@canal::text = '' OR c.canal = @canal)
  -- O filtro compara contra o status DERIVADO, não contra a coluna. Pausar grava
  -- só `paused`, então "IA pausada" nunca casava nada e "IA" trazia as pausadas
  -- junto. A expressão espelha conversa.StatusDaConversa — as duas precisam
  -- concordar, e é por isso que a ordem dos ramos é a mesma: humano vence a
  -- pausa, a pausa vence o status gravado.
  AND (cardinality(@status::text[]) = 0 OR
       (CASE WHEN c.human THEN 'human'
             WHEN c.paused THEN 'paused'
             WHEN c.status = '' THEN 'ia'
             ELSE c.status END) = ANY(@status::text[]))
  AND (@stage_label::text = '' OR c.stage = @stage_label)
  -- As datas vêm com uma flag em vez de NULL: o sqlc tipa o parâmetro como
  -- time.Time não-anulável, e o zero de Go (ano 1) faria o filtro de "até"
  -- excluir tudo em silêncio.
  AND (NOT @filtrar_desde::boolean OR c.last_message_at >= @desde)
  AND (NOT @filtrar_ate::boolean OR c.last_message_at <= @ate)
  -- O responsável é a carteira de cada pessoa. A flag existe pela mesma razão
  -- das datas: o sqlc tipa o uuid como não-anulável, e o uuid zero casaria com
  -- nada em silêncio em vez de significar "sem filtro".
  AND (NOT @filtrar_responsavel::boolean OR c.assignee_user_id = @responsavel)
  AND (NOT @so_sem_responsavel::boolean OR c.assignee_user_id IS NULL)
  AND (NOT @so_nao_lidas::boolean OR c.unread > 0)
  -- Importados que ainda não escreveram: o inbox os esconde por padrão (seriam
  -- mil conversas vazias no topo), e o quadro os mostra. Flag + valor pelo
  -- mesmo motivo das datas.
  AND (NOT @filtrar_importados::boolean OR
       EXISTS (SELECT 1 FROM imported_leads li WHERE li.conversation_id = c.id AND li.first_contact_at IS NULL) = @so_importados::boolean);

-- name: BuscarConversaV1 :one
SELECT * FROM conversations WHERE id = @id AND account_id = @account_id;

-- ListarMensagensV1 devolve da mais nova para a mais velha, com cursor.
--
-- A paginação é por cursor (@antes de created_at), não por offset. Numa thread
-- que recebe mensagem nova enquanto o usuário rola para trás, o offset se
-- desloca e repete ou pula linhas; o cursor é estável — é o que o contrato
-- chama de "before". Sem @filtrar_antes, devolve o lote mais recente.
-- name: ListarMensagensV1 :many
SELECT * FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND (NOT @filtrar_antes::boolean OR created_at < @antes)
ORDER BY created_at DESC
LIMIT @lim;

-- ListarCorposEnviadosV1 é o texto de tudo que SAIU para o lead nesta
-- conversa — da IA, do atendente pelo painel ou pelo celular, da automação, a
-- legenda de um produto enviado. O filtro é a direção, não uma lista de
-- autores: o lead recebeu a mensagem fosse quem fosse que escreveu, e uma
-- lista esquece o próximo autor que aparecer. O corte (@antes) é ESTRITO,
-- como no ListarMensagensV1: a banca reencena a resposta gravada naquele
-- instante, e ela não pode contar como já recebida por ela mesma.
-- name: ListarCorposEnviadosV1 :many
SELECT body FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND direction = 'out' AND body <> ''
  AND (NOT @filtrar_antes::boolean OR created_at < @antes)
ORDER BY created_at DESC
LIMIT @lim;

-- name: ContarMensagensV1 :one
SELECT count(*) FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id;

-- name: EtapasDistintasV1 :many
SELECT DISTINCT stage FROM conversations
WHERE account_id = @account_id AND stage <> ''
ORDER BY stage;

-- name: BuscarSubdominioDaContaV1 :one
SELECT subdomain FROM accounts WHERE id = @id;

-- Ações sobre a conversa. Cada UPDATE é escopo de conta e devolve a linha
-- inteira, para o handler responder com a conversa já atualizada sem uma
-- segunda ida ao banco.

-- name: PausarConversaV1 :one
UPDATE conversations SET paused = true
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: RetomarConversaV1 :one
UPDATE conversations SET paused = false
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- AssumirConversaV1 tira a IA do volante: um humano assume, a conversa deixa de
-- estar pausada porque agora tem quem responda.
-- name: AssumirConversaV1 :one
UPDATE conversations SET human = true, paused = false, status = 'human'
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- LiberarConversaV1 devolve o atendimento para a IA.
-- name: LiberarConversaV1 :one
UPDATE conversations SET human = false, paused = false, status = 'ia'
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- EncerrarConversaV1 fecha o atendimento: a IA para e a conversa sai da fila
-- de quem opera. Não apaga nem esconde nada — o histórico continua lá.
--
-- `paused` vai junto com o status porque é `paused` que o turno consulta antes
-- de falar; status sozinho seria um rótulo bonito que não cala a IA.
-- name: EncerrarConversaV1 :one
UPDATE conversations SET status = 'closed', paused = true
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- ReabrirConversaPorMensagemV1 desfaz o encerramento quando o lead volta a
-- escrever. Sem isto, um "obrigado, até mais" encerrado pela IA deixaria a
-- conversa muda para sempre — o lead escreve de novo semana que vem e ninguém
-- responde. Só mexe em conversa ENCERRADA: pausa posta por humano e conversa
-- assumida continuam como estão, porque ali a decisão foi de uma pessoa.
-- name: ReabrirConversaPorMensagemV1 :exec
UPDATE conversations SET status = 'ia', paused = false
WHERE id = @id AND account_id = @account_id AND status = 'closed' AND human = false;
