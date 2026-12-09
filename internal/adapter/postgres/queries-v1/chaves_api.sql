-- Chaves de API por conta (migration 021).

-- CriarChaveAPIV1 devolve já com o nome de quem criou, que é o que o painel
-- mostra na lista.
-- name: CriarChaveAPIV1 :one
WITH nova AS (
  INSERT INTO chaves_api (account_id, nome, papel, hash, dica, criada_por)
  VALUES (@account_id, @nome, @papel, @hash, @dica, @criada_por)
  RETURNING *
)
SELECT nova.id, nova.account_id, nova.nome, nova.papel, nova.dica, nova.criada_por,
       nova.criada_em, nova.ultimo_uso_em, u.name AS criada_por_nome
FROM nova JOIN users u ON u.id = nova.criada_por;

-- name: ListarChavesAPIV1 :many
SELECT c.id, c.account_id, c.nome, c.papel, c.dica, c.criada_por,
       c.criada_em, c.ultimo_uso_em, u.name AS criada_por_nome
FROM chaves_api c JOIN users u ON u.id = c.criada_por
WHERE c.account_id = @account_id AND c.revogada_em IS NULL
ORDER BY c.criada_em DESC, c.id;

-- name: ContarChavesAPIAtivasV1 :one
SELECT count(*) FROM chaves_api WHERE account_id = @account_id AND revogada_em IS NULL;

-- name: RevogarChaveAPIV1 :execrows
UPDATE chaves_api SET revogada_em = now()
WHERE id = @id AND account_id = @account_id AND revogada_em IS NULL;

-- BuscarChaveAPIAtivaPorHashV1 é cross-tenant de propósito: é a autenticação,
-- e a conta só se sabe depois de achar a chave.
-- name: BuscarChaveAPIAtivaPorHashV1 :one
SELECT id, account_id, papel, criada_por FROM chaves_api
WHERE hash = @hash AND revogada_em IS NULL;

-- RegistrarUsoChaveAPIV1 grava no máximo uma vez por minuto: um sistema que
-- chama a API em rajada não vira uma escrita por requisição.
-- name: RegistrarUsoChaveAPIV1 :exec
UPDATE chaves_api SET ultimo_uso_em = now()
WHERE id = @id AND (ultimo_uso_em IS NULL OR ultimo_uso_em < now() - interval '1 minute');
