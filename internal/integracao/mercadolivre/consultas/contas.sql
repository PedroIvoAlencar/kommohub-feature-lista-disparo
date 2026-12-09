-- O app e as conexões de cada conta.

-- name: GuardarApp :one
INSERT INTO integracao_mercadolivre.apps (account_id, client_id, segredo)
VALUES (@account_id, @client_id, @segredo)
ON CONFLICT (account_id) DO UPDATE SET
  client_id = excluded.client_id, segredo = excluded.segredo, atualizado_em = now()
RETURNING *;

-- name: BuscarApp :one
SELECT * FROM integracao_mercadolivre.apps WHERE account_id = @account_id;

-- GuardarConexao é a autorização que terminou: tokens novos, conta conectada.
-- Reconectar o mesmo vendedor reaproveita a linha (e o id que está no AAD
-- dos tokens — por isso os tokens são selados DEPOIS, com o id devolvido).
-- name: GuardarConexao :one
INSERT INTO integracao_mercadolivre.conexoes (account_id, seller_id, apelido, nome, status, motivo, conectada_em)
VALUES (@account_id, @seller_id, @apelido, @nome, 'conectada', '', now())
ON CONFLICT (account_id, seller_id) DO UPDATE SET
  apelido = excluded.apelido, nome = excluded.nome,
  status = 'conectada', motivo = '', conectada_em = now()
RETURNING *;

-- name: GravarTokens :exec
UPDATE integracao_mercadolivre.conexoes
SET access = @access, refresh = @refresh, expira_em = @expira_em, renovado_em = now()
WHERE id = @id;

-- name: ConexoesDaConta :many
SELECT * FROM integracao_mercadolivre.conexoes WHERE account_id = @account_id ORDER BY conectada_em, id;

-- name: ConexaoDoVendedor :one
SELECT * FROM integracao_mercadolivre.conexoes WHERE account_id = @account_id AND seller_id = @seller_id;

-- ConexaoParaRenovar trava a linha: duas renovações ao mesmo tempo gastariam
-- o refresh token duas vezes, e a segunda perderia a conta (ele é de uso
-- único). Quem chega depois espera, relê e vê que já foi renovado.
-- name: ConexaoParaRenovar :one
SELECT * FROM integracao_mercadolivre.conexoes WHERE id = @id FOR UPDATE;

-- name: ConexoesAVencer :many
SELECT id FROM integracao_mercadolivre.conexoes
WHERE status = 'conectada' AND refresh IS NOT NULL AND (expira_em IS NULL OR expira_em < @limite)
ORDER BY expira_em NULLS FIRST
LIMIT 50;

-- MarcarConexao muda o estado; fora de "conectada" os tokens são apagados —
-- token que ninguém vai usar não fica guardado.
-- name: MarcarConexao :exec
UPDATE integracao_mercadolivre.conexoes
SET status = @status, motivo = @motivo,
    access = CASE WHEN @status = 'conectada' THEN access ELSE NULL END,
    refresh = CASE WHEN @status = 'conectada' THEN refresh ELSE NULL END,
    expira_em = CASE WHEN @status = 'conectada' THEN expira_em ELSE NULL END
WHERE id = @id;

-- name: MarcarUltimaNotificacao :exec
UPDATE integracao_mercadolivre.conexoes SET ultima_notificacao_em = now()
WHERE account_id = @account_id AND seller_id = @seller_id;

-- name: CriarAutorizacaoPendente :exec
INSERT INTO integracao_mercadolivre.oauth_pendentes (nonce, account_id, verificador, expira_em)
VALUES (@nonce, @account_id, @verificador, @expira_em);

-- TomarAutorizacaoPendente consome o state: de uso único, mesmo que o
-- navegador volte duas vezes.
-- name: TomarAutorizacaoPendente :one
DELETE FROM integracao_mercadolivre.oauth_pendentes WHERE nonce = @nonce RETURNING *;

-- name: LimparAutorizacoesVencidas :execrows
DELETE FROM integracao_mercadolivre.oauth_pendentes WHERE expira_em < now();

-- RemoverConta apaga tudo o que o serviço guarda da conta. As FKs para
-- public.accounts fazem isso quando a conta some; aqui é a conta que tirou a
-- integração.
-- name: RemoverAppDaConta :exec
DELETE FROM integracao_mercadolivre.apps WHERE account_id = @account_id;
-- name: RemoverConexoesDaConta :exec
DELETE FROM integracao_mercadolivre.conexoes WHERE account_id = @account_id;
-- name: RemoverPendentesDaConta :exec
DELETE FROM integracao_mercadolivre.oauth_pendentes WHERE account_id = @account_id;
-- name: RemoverNotificacoesDaConta :exec
DELETE FROM integracao_mercadolivre.notificacoes WHERE account_id = @account_id;
-- name: RemoverEventosDaConta :exec
DELETE FROM integracao_mercadolivre.eventos_saida WHERE account_id = @account_id;
