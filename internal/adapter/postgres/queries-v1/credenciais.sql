-- Credenciais de integração, no schema de produção.
--
-- O valor cifrado (AES-256-GCM, chave hex de 32 bytes = SECRETS_KEY) mora em
-- secret_ref, em hex. Quem lê decifra com crypto.AbridorV1 e descarta o valor
-- em claro assim que usa. Ver a confirmação do esquema em docs/decisoes.md.

-- ExisteCredencialV1 diz se a conta tem um segredo daquele tipo — é o que a
-- listagem usa para mostrar o status do Kommo sem decifrar nada.
-- name: ExisteCredencialV1 :one
SELECT EXISTS(
  SELECT 1 FROM credentials WHERE account_id = @account_id AND kind = @kind
);

-- name: BuscarCredencialV1 :one
SELECT secret_ref FROM credentials
WHERE account_id = @account_id AND kind = @kind;

-- name: ListarCredenciaisDaContaV1 :many
SELECT kind, secret_ref FROM credentials
WHERE account_id = @account_id;

-- SalvarCredencialV1 grava (upsert) o segredo cifrado. A conta tem no máximo
-- uma credencial de cada tipo (UNIQUE account_id, kind).
-- name: SalvarCredencialV1 :exec
INSERT INTO credentials (account_id, kind, secret_ref)
VALUES (@account_id, @kind, @secret_ref)
ON CONFLICT (account_id, kind) DO UPDATE SET
    secret_ref = excluded.secret_ref,
    updated_at = now();

-- name: RemoverCredencialV1 :exec
DELETE FROM credentials WHERE account_id = @account_id AND kind = @kind;
