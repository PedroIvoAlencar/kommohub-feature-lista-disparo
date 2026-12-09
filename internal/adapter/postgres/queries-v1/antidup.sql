-- O livro-razão anti-duplicata das automações: um registro por DISPARO
-- (regra ou passo de cadência) por CONVERSA — a identidade estável que
-- automation_runs não tem (lead_label é nome livre e se repete).
--
-- É ele que sustenta as duas garantias do motor:
--   1. recência por (regra, conversa): a mesma regra não re-dispara na mesma
--      conversa dentro da janela — em qualquer gatilho;
--   2. cooldown global de fala automática: nenhuma mensagem de automação ou
--      cadência sai para uma conversa que acabou de receber outra, seja de
--      qual regra for. Era cada mensagem a mais uma chance de o canal do
--      Kommo abrir card duplicado na resposta do lead.
--
-- Tabela de trabalho, não de histórico: o tick limpa o que passa de 30 dias.

-- name: RegistrarDisparoV1 :exec
INSERT INTO automation_dispatches (account_id, conversation_id, rule_id, kind, message_sent)
VALUES (@account_id, @conversation_id, @rule_id, @kind, @message_sent);

-- name: ContarDisparosRecentesDaRegraV1 :one
SELECT count(*) FROM automation_dispatches
WHERE account_id = @account_id AND rule_id = @rule_id
  AND conversation_id = @conversation_id AND created_at >= @desde;

-- name: ContarMensagensAutomaticasRecentesV1 :one
SELECT count(*) FROM automation_dispatches
WHERE account_id = @account_id AND conversation_id = @conversation_id
  AND message_sent AND created_at >= @desde;

-- name: LimparDisparosAntigosV1 :execrows
DELETE FROM automation_dispatches WHERE created_at < now() - interval '30 days';
