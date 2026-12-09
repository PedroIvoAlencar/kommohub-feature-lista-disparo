-- +goose Up

-- O índice de subdomínio não excluía as contas apagadas, então reconectar o
-- mesmo Kommo depois de apagar a conta batia em violação de unicidade — e a
-- conta antiga nem aparece mais no painel para o usuário entender o motivo.
--
-- Com o soft delete, a unicidade só faz sentido entre as contas vivas.
DROP INDEX IF EXISTS accounts_org_subdomain_key;

CREATE UNIQUE INDEX accounts_org_subdomain_key
    ON accounts (org_id, subdomain)
    WHERE subdomain IS NOT NULL AND deleted_at IS NULL;

-- +goose Down

DROP INDEX IF EXISTS accounts_org_subdomain_key;

CREATE UNIQUE INDEX accounts_org_subdomain_key
    ON accounts (org_id, subdomain)
    WHERE subdomain IS NOT NULL;
