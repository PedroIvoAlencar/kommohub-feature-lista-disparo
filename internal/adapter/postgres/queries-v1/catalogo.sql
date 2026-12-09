-- Funis, etapas, campos e tags — o espelho local do Kommo (já sincronizado
-- pelo v1). As telas leem daqui, não do CRM ao vivo: o sync já trouxe.

-- name: ListarFunisV1 :many
SELECT * FROM pipelines WHERE account_id = @account_id ORDER BY sort, name;

-- name: ListarEtapasDoFunilV1 :many
SELECT * FROM pipeline_stages
WHERE account_id = @account_id AND pipeline_id = @pipeline_id
ORDER BY sort;

-- name: ListarTodasEtapasV1 :many
SELECT * FROM pipeline_stages WHERE account_id = @account_id ORDER BY pipeline_id, sort;

-- name: ContarLeadsPorEtapaV1 :many
SELECT stage, count(*) AS total FROM conversations
WHERE account_id = @account_id AND stage <> ''
GROUP BY stage;

-- name: ListarCamposV1 :many
SELECT * FROM custom_fields
WHERE account_id = @account_id AND entity = @entity
ORDER BY sort, name;

-- ListarCamposAiFillV1 são os campos que a reavaliação de ficha extrai da
-- conversa: os de lead com preenchimento por IA ligado e já sincronizados (sem
-- external_id não há onde escrever no Kommo).
-- name: ListarCamposAiFillV1 :many
-- Sem exigir external_id: campo local também é preenchível — o DESTINO da
-- escrita (card do Kommo ou custom_field_values) é decidido na execução.
-- Era este filtro que zerava preencher_campo e a reavaliação no CRM nativo.
SELECT * FROM custom_fields
WHERE account_id = @account_id AND entity = 'lead'
  AND ai_fill_enabled = true
ORDER BY sort, name;

-- name: ListarTagsV1 :many
SELECT * FROM tags
WHERE account_id = @account_id AND entity = @entity
ORDER BY name;

-- ============================ escrita ============================
-- Funis, etapas e campos são donos da conta (não vêm só do Kommo): a tela de
-- Configurações cria e edita direto. Cada escrita é escopo de conta.

-- CriarFunilV1 põe o funil no fim da ordem atual.
-- name: CriarFunilV1 :one
INSERT INTO pipelines (account_id, name, sort)
VALUES (@account_id, @name,
        (SELECT coalesce(max(sort)+1, 0) FROM pipelines WHERE account_id = @account_id))
RETURNING *;

-- name: AtualizarFunilV1 :one
UPDATE pipelines SET name = @name, updated_at = now()
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- ContarEtapasDoFunilV1 sustenta a recusa de apagar um funil com etapas: apagar
-- em cascata levaria as etapas junto sem o usuário perceber.
-- name: ContarEtapasDoFunilV1 :one
SELECT count(*) FROM pipeline_stages WHERE pipeline_id = @pipeline_id AND account_id = @account_id;

-- name: ExcluirFunilV1 :execrows
DELETE FROM pipelines WHERE id = @id AND account_id = @account_id;

-- CriarEtapaV1 nasce local (ainda não existe no Kommo). Sem @sort, vai para o fim.
-- name: CriarEtapaV1 :one
INSERT INTO pipeline_stages (account_id, pipeline_id, name, color, sort, sync_state)
VALUES (@account_id, @pipeline_id, @name, @color,
        coalesce(sqlc.narg('sort')::int,
                 (SELECT coalesce(max(sort)+1, 0) FROM pipeline_stages WHERE pipeline_id = @pipeline_id)),
        'local')
RETURNING *;

-- AtualizarEtapaV1 é parcial. Uma etapa que já estava sincronizada vira
-- 'pending' ao ser editada: o sync sabe que há mudança local para empurrar.
-- name: AtualizarEtapaV1 :one
UPDATE pipeline_stages SET
    name = coalesce(sqlc.narg('name'), name),
    color = coalesce(sqlc.narg('color'), color),
    updated_at = now(),
    sync_state = CASE WHEN sync_state = 'synced' THEN 'pending' ELSE sync_state END
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- ReordenarEtapaV1 regrava o sort de uma etapa. O handler chama uma vez por
-- etapa dentro de uma transação, então a reordenação inteira é atômica
-- (corrige a lacuna 02 — reordenação de etapas agora persiste).
-- name: ReordenarEtapaV1 :exec
UPDATE pipeline_stages SET sort = @sort, updated_at = now()
WHERE id = @id AND account_id = @account_id AND pipeline_id = @pipeline_id;

-- name: ExcluirEtapaV1 :execrows
DELETE FROM pipeline_stages WHERE id = @id AND account_id = @account_id;

-- CriarCampoV1 nasce local. enums guarda as opções de select/multiselect.
-- name: CriarCampoV1 :one
INSERT INTO custom_fields
    (account_id, entity, name, field_type, required, ai_fill_enabled, ai_fill_instruction, sort, enums, sync_state)
VALUES
    (@account_id, @entity, @name, @field_type, @required, @ai_fill_enabled, @ai_fill_instruction,
     (SELECT coalesce(max(sort)+1, 0) FROM custom_fields WHERE account_id = @account_id AND entity = @entity),
     @enums, 'local')
RETURNING *;

-- name: AtualizarCampoV1 :one
UPDATE custom_fields SET
    name = coalesce(sqlc.narg('name'), name),
    field_type = coalesce(sqlc.narg('field_type'), field_type),
    required = coalesce(sqlc.narg('required'), required),
    ai_fill_enabled = coalesce(sqlc.narg('ai_fill_enabled'), ai_fill_enabled),
    ai_fill_instruction = coalesce(sqlc.narg('ai_fill_instruction'), ai_fill_instruction),
    enums = coalesce(sqlc.narg('enums')::jsonb, enums),
    updated_at = now(),
    sync_state = CASE WHEN sync_state = 'synced' THEN 'pending' ELSE sync_state END
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: ExcluirCampoV1 :execrows
DELETE FROM custom_fields WHERE id = @id AND account_id = @account_id;

-- BuscarEtapaV1 e BuscarCampoV1 confirmam posse antes de editar/apagar, para
-- separar 404 (não é da conta) de erro real.
-- name: BuscarEtapaV1 :one
SELECT * FROM pipeline_stages WHERE id = @id AND account_id = @account_id;

-- name: BuscarCampoV1 :one
SELECT * FROM custom_fields WHERE id = @id AND account_id = @account_id;

-- BuscarEtapaPorNomeV1 resolve a etapa da conversa a partir dos NOMES que o sync
-- gravou (conversations.funnel/stage são texto). É o que o tick periódico usa
-- para saber em que etapa o lead está — sem isto, condição de etapa em regra
-- periódica nunca casa (o evento periódico não traz etapa).
-- name: BuscarEtapaPorNomeV1 :one
SELECT s.* FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.account_id = @account_id AND p.name = @funil AND s.name = @etapa
LIMIT 1;

-- name: BuscarFunilV1 :one
SELECT * FROM pipelines WHERE id = @id AND account_id = @account_id;

-- NomesDaEtapaExternaV1 traduz o status_id do Kommo nos NOMES de funil e etapa
-- do espelho local. É o que permite gravar funnel/stage na conversa a partir do
-- card, sem depender do sync trazer nome nenhum na resposta do lead.
-- name: NomesDaEtapaExternaV1 :one
SELECT p.name AS funil_nome, s.name AS etapa_nome
FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.account_id = @account_id AND s.external_id = @external_id
LIMIT 1;

-- BuscarEtapaComFunilV1 traz, para uma etapa, o external_id e o FUNIL a que ela
-- pertence — é o que o tool mover_card usa para recusar movimento que trocaria o
-- card de funil (a IA só avança dentro do funil em que o card está).
-- name: BuscarEtapaComFunilV1 :one
SELECT s.external_id AS etapa_ext, p.external_id AS funil_ext,
       s.name AS etapa_nome, p.name AS funil_nome, s.sort AS etapa_sort
FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.id = @id AND s.account_id = @account_id;

-- EtapasPorNomeNaContaV1 acha as etapas com este nome em QUALQUER funil da
-- conta. Devolve todas de propósito: as automações herdadas da v1 guardam a
-- etapa pelo NOME, e nome se repete entre funis ("Incoming leads" existe em
-- todos). Quem chama decide o que fazer com a ambiguidade — adivinhar moveria
-- o card para o funil errado.
-- name: EtapasPorNomeNaContaV1 :many
SELECT s.* FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE p.account_id = @account_id AND lower(btrim(s.name)) = lower(btrim(@nome::text));

-- ---- catálogo de produtos (o que o agente pode mostrar ao lead) ----

-- name: ListarProdutosV1 :many
SELECT * FROM products WHERE account_id = @account_id ORDER BY active DESC, name;

-- ListarProdutosAtivosV1 é o que o turno injeta na descrição da ferramenta:
-- produto inativo não é oferecido ao modelo.
-- name: ListarProdutosAtivosV1 :many
SELECT * FROM products WHERE account_id = @account_id AND active = true ORDER BY name;

-- name: BuscarProdutoV1 :one
SELECT * FROM products WHERE id = @id AND account_id = @account_id;

-- name: CriarProdutoV1 :one
INSERT INTO products (account_id, name, description, media_type, media_url, media_key, media_name, caption, file_name, active)
VALUES (@account_id, @name, @description, @media_type, @media_url, @media_key, @media_name, @caption, @file_name, @active)
RETURNING *;

-- name: AtualizarProdutoV1 :one
UPDATE products SET name = @name, description = @description, media_type = @media_type,
  media_url = @media_url, media_key = @media_key, media_name = @media_name,
  caption = @caption, file_name = @file_name, active = @active, updated_at = now()
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- name: ExcluirProdutoV1 :execrows
DELETE FROM products WHERE id = @id AND account_id = @account_id;
