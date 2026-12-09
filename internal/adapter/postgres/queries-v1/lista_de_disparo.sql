-- Lista de disparo: o cadastro do que se pretende contatar. Separada da fila
-- (envios_automaticos) porque a lista é INTENÇÃO (verificado + disparado +
-- observação) e a fila é EXECUÇÃO. Padrão do ingestao.sql: @snake_case,
-- sqlc.narg para opcional, RETURNING *.

-- name: ListarListaDeDisparoV1 :many
SELECT * FROM lista_de_disparo
WHERE account_id = @account_id
  AND (@q::text = ''
       OR nome      ILIKE '%' || @q || '%'
       OR numero    ILIKE '%' || @q || '%'
       OR instagram ILIKE '%' || @q || '%')
  AND (sqlc.narg('verificado')::boolean IS NULL OR verificado = sqlc.narg('verificado')::boolean)
  AND (sqlc.narg('disparado')::boolean  IS NULL OR disparado  = sqlc.narg('disparado')::boolean)
  AND (NOT @so_com_observacao::boolean OR observacao <> '')
ORDER BY disparado, verificado, atualizado_em DESC
LIMIT @lim OFFSET @desloc;

-- name: ContarListaDeDisparoV1 :one
SELECT count(*) FROM lista_de_disparo
WHERE account_id = @account_id
  AND (@q::text = ''
       OR nome      ILIKE '%' || @q || '%'
       OR numero    ILIKE '%' || @q || '%'
       OR instagram ILIKE '%' || @q || '%')
  AND (sqlc.narg('verificado')::boolean IS NULL OR verificado = sqlc.narg('verificado')::boolean)
  AND (sqlc.narg('disparado')::boolean  IS NULL OR disparado  = sqlc.narg('disparado')::boolean)
  AND (NOT @so_com_observacao::boolean OR observacao <> '');

-- name: BuscarListaDeDisparoV1 :one
SELECT * FROM lista_de_disparo
WHERE id = @id AND account_id = @account_id;

-- name: BuscarListaDeDisparoPorNumeroV1 :one
SELECT * FROM lista_de_disparo
WHERE account_id = @account_id AND numero = @numero;

-- name: CriarListaDeDisparoV1 :one
INSERT INTO lista_de_disparo (account_id, numero, nome, instagram, criado_por)
VALUES (@account_id, @numero, @nome, @instagram, sqlc.narg('criado_por'))
RETURNING *;

-- name: MarcarVerificadoV1 :one
UPDATE lista_de_disparo
   SET verificado = true,
       verificado_em = COALESCE(verificado_em, now()),
       atualizado_em = now()
 WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: DesmarcarVerificadoV1 :one
UPDATE lista_de_disparo
   SET verificado = false, atualizado_em = now()
 WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: MarcarDisparoV1 :one
UPDATE lista_de_disparo
   SET disparado = true,
       disparado_em = COALESCE(disparado_em, now()),
       atualizado_em = now()
 WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: DesmarcarDisparoV1 :one
UPDATE lista_de_disparo
   SET disparado = false, atualizado_em = now()
 WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: AtualizarListaDeDisparoV1 :one
UPDATE lista_de_disparo
   SET nome       = COALESCE(sqlc.narg('nome')::text,       nome),
       instagram  = COALESCE(sqlc.narg('instagram')::text,  instagram),
       observacao = COALESCE(sqlc.narg('observacao')::text, observacao),
       numero     = COALESCE(sqlc.narg('numero')::text,     numero),
       atualizado_em = now()
 WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: ApagarListaDeDisparoV1 :execrows
DELETE FROM lista_de_disparo
WHERE id = @id AND account_id = @account_id;