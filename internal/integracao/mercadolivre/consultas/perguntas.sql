-- As respostas que o KommoHub manda e o cache do que as perguntas citam.

-- ReservarEnvio abre o envio. Sem linha devolvida, a chave já existe: quem
-- chama lê o que aconteceu com ela (BuscarEnvio).
-- name: ReservarEnvio :one
INSERT INTO integracao_mercadolivre.envios (account_id, idempotencia, conexao_id, thread_tipo, thread_id, texto)
VALUES (@account_id, @idempotencia, @conexao_id, @thread_tipo, @thread_id, @texto)
ON CONFLICT (account_id, idempotencia) DO NOTHING
RETURNING *;

-- name: BuscarEnvio :one
SELECT * FROM integracao_mercadolivre.envios WHERE account_id = @account_id AND idempotencia = @idempotencia;

-- name: ConcluirEnvio :exec
UPDATE integracao_mercadolivre.envios
SET status = 'enviado', id_externo = @id_externo, erro = '', enviado_em = now()
WHERE account_id = @account_id AND idempotencia = @idempotencia;

-- name: FalharEnvio :exec
UPDATE integracao_mercadolivre.envios SET status = 'falhou', erro = @erro
WHERE account_id = @account_id AND idempotencia = @idempotencia;

-- RespondidaPeloKommoHub diz se a resposta que apareceu numa thread saiu
-- daqui. 'enviando' conta: a notificação da resposta pode chegar antes de a
-- chamada ao Mercado Livre voltar.
-- name: RespondidaPeloKommoHub :one
SELECT EXISTS (
  SELECT 1 FROM integracao_mercadolivre.envios
  WHERE conexao_id = @conexao_id AND thread_tipo = @thread_tipo AND thread_id = @thread_id
    AND status IN ('enviando', 'enviado')
)::boolean AS nossa;

-- name: BuscarComprador :one
SELECT * FROM integracao_mercadolivre.compradores
WHERE user_id = @user_id AND atualizado_em > now() - interval '7 days';

-- name: GuardarComprador :exec
INSERT INTO integracao_mercadolivre.compradores (user_id, apelido)
VALUES (@user_id, @apelido)
ON CONFLICT (user_id) DO UPDATE SET apelido = EXCLUDED.apelido, atualizado_em = now();

-- O preço e o estoque mudam: o anúncio guardado vale por uma hora.
-- name: BuscarAnuncio :one
SELECT * FROM integracao_mercadolivre.anuncios
WHERE item_id = @item_id AND atualizado_em > now() - interval '1 hour';

-- name: GuardarAnuncio :exec
INSERT INTO integracao_mercadolivre.anuncios (item_id, titulo, preco, moeda, estoque, link, miniatura)
VALUES (@item_id, @titulo, @preco, @moeda, @estoque, @link, @miniatura)
ON CONFLICT (item_id) DO UPDATE SET titulo = EXCLUDED.titulo, preco = EXCLUDED.preco, moeda = EXCLUDED.moeda,
  estoque = EXCLUDED.estoque, link = EXCLUDED.link, miniatura = EXCLUDED.miniatura, atualizado_em = now();

-- name: RemoverEnviosDaConta :exec
DELETE FROM integracao_mercadolivre.envios WHERE account_id = @account_id;

-- name: ConexoesConectadas :many
SELECT * FROM integracao_mercadolivre.conexoes WHERE status = 'conectada' ORDER BY account_id, seller_id;
