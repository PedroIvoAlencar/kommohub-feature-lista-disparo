-- +goose Up

-- Três ações novas nas automações: as duas de tarefa do Kommo e a remoção de
-- tag, que faltava do lado oposto de adicionar_tag.
--
-- ALTER TYPE ... ADD VALUE não roda dentro de transação no Postgres, e o goose
-- envolve cada migration numa por padrão — daí o NO TRANSACTION.

-- +goose NO TRANSACTION
ALTER TYPE action_type ADD VALUE IF NOT EXISTS 'remover_tag';
ALTER TYPE action_type ADD VALUE IF NOT EXISTS 'criar_tarefa';
ALTER TYPE action_type ADD VALUE IF NOT EXISTS 'concluir_tarefas';

-- +goose Down

-- Postgres não remove valor de enum. Desfazer exigiria recriar o tipo e
-- reescrever todas as colunas que o usam — e apagaria as regras que já
-- estivessem usando as ações novas. Deixar o valor sobrando é inofensivo.
SELECT 1;
