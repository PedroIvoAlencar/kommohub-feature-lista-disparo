-- Sincronização com o Kommo (fase 3).
--
-- O "diff" é o conjunto de mudanças locais ainda não empurradas: itens do
-- catálogo com sync_state diferente de 'synced'. pipelines não tem sync_state
-- (é sempre espelho), então o diff cobre etapas, campos e tags.

-- name: ListarEtapasPendentesV1 :many
SELECT s.*, p.external_id AS funil_externo_id
FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.account_id = @account_id AND s.sync_state <> 'synced'
ORDER BY s.sort;

-- name: ListarCamposPendentesV1 :many
SELECT * FROM custom_fields WHERE account_id = @account_id AND sync_state <> 'synced' ORDER BY entity, sort;

-- name: ListarTagsPendentesV1 :many
SELECT * FROM tags WHERE account_id = @account_id AND sync_state <> 'synced' ORDER BY entity, name;

-- ---- upsert por external_id (import: puxar do Kommo) ----
-- Sem UNIQUE(account_id, external_id) no schema, o casamento é feito à mão:
-- estas buscam o local correspondente; o handler decide inserir ou atualizar.

-- name: BuscarFunilPorExternoV1 :one
SELECT * FROM pipelines WHERE account_id = @account_id AND external_id = @external_id;

-- name: InserirFunilSyncV1 :one
INSERT INTO pipelines (account_id, external_id, name, sort) VALUES (@account_id, @external_id, @name, @sort) RETURNING *;

-- name: AtualizarFunilSyncV1 :exec
UPDATE pipelines SET name = @name, sort = @sort, updated_at = now() WHERE id = @id AND account_id = @account_id;

-- name: BuscarEtapaPorExternoV1 :one
SELECT * FROM pipeline_stages WHERE account_id = @account_id AND external_id = @external_id;

-- BuscarEtapaPorExternoNoFunilV1 é a busca do SYNC, e inclui o funil de
-- propósito: no Kommo os status de fechamento — 142 "Venda ganha" e 143 "Venda
-- perdida" — são do SISTEMA e têm o MESMO id em TODOS os funis da conta.
-- Procurando só por external_id, o sync achava a linha do funil anterior e a
-- MOVIA (o update grava pipeline_id), então só o último funil sincronizado
-- ficava com ganha/perdida e os outros perdiam as duas — foi o que sumiu com
-- elas do "Funil de vendas" da bestlaser.
-- name: BuscarEtapaPorExternoNoFunilV1 :one
SELECT * FROM pipeline_stages
WHERE account_id = @account_id AND pipeline_id = @pipeline_id AND external_id = @external_id;

-- BuscarEtapaDoCardV1 traduz o par (pipeline_id, status_id) que o Kommo manda
-- no card/webhook para a etapa local. É o par que identifica a etapa de
-- verdade: o status 142/143 sozinho aponta para um funil qualquer da conta.
-- name: BuscarEtapaDoCardV1 :one
SELECT s.* FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
WHERE s.account_id = @account_id AND p.external_id = @funil_externo
  AND s.external_id = @etapa_externa;

-- name: InserirEtapaSyncV1 :exec
INSERT INTO pipeline_stages (account_id, pipeline_id, external_id, name, color, sort, sync_state)
VALUES (@account_id, @pipeline_id, @external_id, @name, @color, @sort, 'synced');

-- name: AtualizarEtapaSyncV1 :exec
UPDATE pipeline_stages SET pipeline_id = @pipeline_id, name = @name, color = @color, sort = @sort,
  sync_state = 'synced', updated_at = now() WHERE id = @id AND account_id = @account_id;

-- name: BuscarCampoPorExternoV1 :one
SELECT * FROM custom_fields WHERE account_id = @account_id AND external_id = @external_id;

-- name: InserirCampoSyncV1 :exec
INSERT INTO custom_fields (account_id, external_id, entity, name, field_type, required, sort, sync_state)
VALUES (@account_id, @external_id, @entity, @name, @field_type, @required, @sort, 'synced');

-- name: AtualizarCampoSyncV1 :exec
UPDATE custom_fields SET name = @name, field_type = @field_type, required = @required,
  sync_state = 'synced', updated_at = now() WHERE id = @id AND account_id = @account_id;

-- name: BuscarTagPorExternoV1 :one
SELECT * FROM tags WHERE account_id = @account_id AND external_id = @external_id;

-- name: InserirTagSyncV1 :exec
INSERT INTO tags (account_id, external_id, entity, name, sync_state) VALUES (@account_id, @external_id, @entity, @name, 'synced');

-- name: AtualizarTagSyncV1 :exec
UPDATE tags SET name = @name, sync_state = 'synced' WHERE id = @id AND account_id = @account_id;

-- ---- marcar sincronizado após empurrar (apply) ----
-- name: MarcarEtapaSyncedV1 :exec
UPDATE pipeline_stages SET external_id = @external_id, sync_state = 'synced', updated_at = now()
WHERE id = @id AND account_id = @account_id;

-- name: MarcarCampoSyncedV1 :exec
UPDATE custom_fields SET external_id = @external_id, sync_state = 'synced', updated_at = now()
WHERE id = @id AND account_id = @account_id;

-- name: MarcarFunilExternoV1 :exec
UPDATE pipelines SET external_id = @external_id, updated_at = now() WHERE id = @id AND account_id = @account_id;

-- name: RegistrarSyncOpV1 :exec
INSERT INTO sync_operations (account_id, kind, status, summary) VALUES (@account_id, @kind, @status, @summary);
