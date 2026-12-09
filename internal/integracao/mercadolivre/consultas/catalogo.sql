-- O catálogo dos vendedores.

-- UsarCatalogo: o núcleo pediu o endereço do catálogo destes vendedores.
-- name: UsarCatalogo :many
UPDATE integracao_mercadolivre.conexoes SET catalogo_usado_em = now()
WHERE account_id = @account_id AND seller_id = ANY(@vendedores::bigint[]) AND status = 'conectada'
RETURNING id, seller_id;

-- ConexoesDoCatalogo: as conexões ativas dos vendedores de um endereço.
-- name: ConexoesDoCatalogo :many
SELECT * FROM integracao_mercadolivre.conexoes
WHERE account_id = @account_id AND seller_id = ANY(@vendedores::bigint[]) AND status = 'conectada'
ORDER BY seller_id;

-- TomarCatalogoParaSincronizar reivindica o próximo catálogo em uso que nunca
-- foi conferido por inteiro ou que passou de um dia. O prazo protege das duas
-- réplicas de um deploy fazerem a mesma varredura.
-- name: TomarCatalogoParaSincronizar :one
UPDATE integracao_mercadolivre.conexoes SET catalogo_ate = now() + interval '20 minutes'
WHERE id = (
  SELECT c.id FROM integracao_mercadolivre.conexoes c
  WHERE c.status = 'conectada' AND c.catalogo_usado_em > now() - interval '7 days'
    AND (c.catalogo_sincronizado_em IS NULL OR c.catalogo_sincronizado_em < now() - interval '24 hours')
    AND (c.catalogo_ate IS NULL OR c.catalogo_ate < now())
  ORDER BY c.catalogo_sincronizado_em NULLS FIRST, c.id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: ConcluirCatalogo :exec
UPDATE integracao_mercadolivre.conexoes
SET catalogo_sincronizado_em = now(), catalogo_ate = NULL, catalogo_erro = ''
WHERE id = @id;

-- FalharCatalogo guarda o motivo e espera antes de tentar de novo: um
-- vendedor que o Mercado Livre recusa não pode virar uma varredura por minuto.
-- name: FalharCatalogo :exec
UPDATE integracao_mercadolivre.conexoes
SET catalogo_ate = now() + interval '15 minutes', catalogo_erro = @erro
WHERE id = @id;

-- GuardarItemDoCatalogo: visto_em vazio é "agora" pelo relógio do banco — o
-- mesmo que RemoverItensNaoVistos usa; o do processo pode estar atrasado e
-- fazer a varredura apagar um anúncio que o tópico acabou de atualizar.
-- name: GuardarItemDoCatalogo :exec
INSERT INTO integracao_mercadolivre.catalogo (conexao_id, item_id, titulo, preco, moeda, estoque, vendidos,
                                              condicao, status, link, miniatura, atributos, busca, visto_em)
VALUES (@conexao_id, @item_id, @titulo, @preco, @moeda, @estoque, @vendidos,
        @condicao, @status, @link, @miniatura, @atributos, @busca, coalesce(sqlc.narg('visto_em')::timestamptz, now()))
ON CONFLICT (conexao_id, item_id) DO UPDATE SET
  titulo = excluded.titulo, preco = excluded.preco, moeda = excluded.moeda, estoque = excluded.estoque,
  vendidos = excluded.vendidos, condicao = excluded.condicao, status = excluded.status, link = excluded.link,
  miniatura = excluded.miniatura, atributos = excluded.atributos, busca = excluded.busca,
  visto_em = GREATEST(integracao_mercadolivre.catalogo.visto_em, excluded.visto_em);

-- RemoverItensNaoVistos: o que a varredura completa não encontrou saiu do ar
-- (pausado, finalizado, apagado). O que o tópico items atualizou durante a
-- varredura tem visto_em mais novo e fica.
-- name: RemoverItensNaoVistos :execrows
DELETE FROM integracao_mercadolivre.catalogo WHERE conexao_id = @conexao_id AND visto_em < @antes;

-- name: RemoverItemDoCatalogo :exec
DELETE FROM integracao_mercadolivre.catalogo WHERE conexao_id = @conexao_id AND item_id = @item_id;

-- name: ItemDoCatalogo :one
SELECT * FROM integracao_mercadolivre.catalogo
WHERE conexao_id = ANY(@conexoes::uuid[]) AND item_id = @item_id
LIMIT 1;

-- BuscarNoCatalogo: os anúncios ativos que casam com ao menos `minimo` das
-- palavras, os que casam com mais primeiro; total é quantos casaram ao todo.
-- name: BuscarNoCatalogo :many
WITH casados AS (
  SELECT c.item_id, c.titulo, c.preco, c.moeda, c.estoque, c.vendidos, c.condicao, c.link,
         (SELECT count(*) FROM unnest(@termos::text[]) AS t(termo) WHERE c.busca LIKE '%' || t.termo || '%')::int AS acertos
  FROM integracao_mercadolivre.catalogo c
  WHERE c.conexao_id = ANY(@conexoes::uuid[]) AND c.status = 'active'
    AND (sqlc.narg('preco_min')::double precision IS NULL OR c.preco >= sqlc.narg('preco_min')::double precision)
    AND (sqlc.narg('preco_max')::double precision IS NULL OR c.preco <= sqlc.narg('preco_max')::double precision)
    AND (NOT @so_com_estoque::boolean OR coalesce(c.estoque, 0) > 0)
    AND (@condicao::text = '' OR c.condicao = @condicao::text)
)
SELECT item_id, titulo, preco, moeda, estoque, vendidos, condicao, link, acertos,
       (count(*) OVER ())::int AS total
FROM casados
WHERE acertos >= @minimo::bigint
ORDER BY acertos DESC, vendidos DESC NULLS LAST, titulo, item_id
LIMIT @limite::int;

-- ResumoDoCatalogo: o diagnóstico da tela — quantos itens ativos por vendedor.
-- name: ResumoDoCatalogo :many
SELECT c.seller_id, (SELECT count(*) FROM integracao_mercadolivre.catalogo i
                     WHERE i.conexao_id = c.id AND i.status = 'active')::int AS itens
FROM integracao_mercadolivre.conexoes c
WHERE c.account_id = @account_id;

-- PedirNovaVarredura: a equipe pediu para buscar o que ficou para trás — o
-- catálogo em uso é lido por inteiro de novo na próxima volta do laço.
-- name: PedirNovaVarredura :execrows
UPDATE integracao_mercadolivre.conexoes SET catalogo_sincronizado_em = NULL
WHERE id = @id AND catalogo_usado_em > now() - interval '7 days';
