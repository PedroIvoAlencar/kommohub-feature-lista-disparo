-- O app e as conexões de cada conta.

-- name: GuardarApp :one
INSERT INTO integracao_olx.apps (account_id, client_id, segredo)
VALUES (@account_id, @client_id, @segredo)
ON CONFLICT (account_id) DO UPDATE SET
  client_id = excluded.client_id, segredo = excluded.segredo, atualizado_em = now()
RETURNING *;

-- name: BuscarApp :one
SELECT * FROM integracao_olx.apps WHERE account_id = @account_id;

-- GuardarConexao é a autorização que terminou. Reconectar o mesmo vendedor
-- reaproveita a linha — e o segredo das URLs dos webhooks, que só nasce na
-- primeira vez: a URL que a OLX já tem cadastrada continua valendo.
-- name: GuardarConexao :one
INSERT INTO integracao_olx.conexoes (account_id, externo, email, nome, segredo_url, segredo_hash, token_webhook, status, motivo, conectada_em)
VALUES (@account_id, @externo, @email, @nome, @segredo_url, @segredo_hash, @token_webhook, 'conectada', '', now())
ON CONFLICT (account_id, externo) DO UPDATE SET
  email = excluded.email, nome = excluded.nome, status = 'conectada', motivo = '', conectada_em = now()
RETURNING *;

-- name: GravarAccess :exec
UPDATE integracao_olx.conexoes SET access = @access WHERE id = @id;

-- name: MarcarWebhooks :exec
UPDATE integracao_olx.conexoes
SET chat_ativo = @chat_ativo, lead_config = @lead_config, anuncio_config = @anuncio_config, webhooks_erro = @webhooks_erro
WHERE id = @id;

-- name: ConexoesDaConta :many
SELECT * FROM integracao_olx.conexoes WHERE account_id = @account_id ORDER BY conectada_em, id;

-- name: ConexaoDoVendedor :one
SELECT * FROM integracao_olx.conexoes WHERE account_id = @account_id AND externo = @externo;

-- ConexaoPeloSegredo acha de quem é uma entrega de webhook.
-- name: ConexaoPeloSegredo :one
SELECT * FROM integracao_olx.conexoes WHERE segredo_hash = @segredo_hash;

-- VendedorEmOutraConta: o webhook do chat da OLX é um por vendedor. Conectar
-- o mesmo vendedor numa segunda conta trocaria a URL, e a primeira pararia
-- de receber sem saber por quê.
-- name: VendedorEmOutraConta :one
SELECT EXISTS (
  SELECT 1 FROM integracao_olx.conexoes
  WHERE externo = @externo AND account_id <> @account_id AND status = 'conectada'
)::boolean AS em_uso;

-- MarcarConexao muda o estado; fora de "conectada" o token é apagado — token
-- que ninguém vai usar não fica guardado. Os ids dos cadastros na OLX ficam:
-- é por eles que a próxima conexão desfaz o que sobrou.
-- name: MarcarConexao :exec
UPDATE integracao_olx.conexoes
SET status = @status, motivo = @motivo,
    access = CASE WHEN @status = 'conectada' THEN access ELSE NULL END
WHERE id = @id;

-- name: CriarAutorizacaoPendente :exec
INSERT INTO integracao_olx.oauth_pendentes (nonce, account_id, expira_em)
VALUES (@nonce, @account_id, @expira_em);

-- TomarAutorizacaoPendente consome o state: de uso único, mesmo que o
-- navegador volte duas vezes.
-- name: TomarAutorizacaoPendente :one
DELETE FROM integracao_olx.oauth_pendentes WHERE nonce = @nonce RETURNING *;

-- name: LimparAutorizacoesVencidas :execrows
DELETE FROM integracao_olx.oauth_pendentes WHERE expira_em < now();

-- RemoverConta apaga tudo o que o serviço guarda da conta. As FKs para
-- public.accounts fazem isso quando a conta some; aqui é a conta que tirou a
-- integração. As entradas saem junto com as conexões (FK).
-- name: RemoverAppDaConta :exec
DELETE FROM integracao_olx.apps WHERE account_id = @account_id;
-- name: RemoverConexoesDaConta :exec
DELETE FROM integracao_olx.conexoes WHERE account_id = @account_id;
-- name: RemoverPendentesDaConta :exec
DELETE FROM integracao_olx.oauth_pendentes WHERE account_id = @account_id;
-- name: RemoverEventosDaConta :exec
DELETE FROM integracao_olx.eventos_saida WHERE account_id = @account_id;
