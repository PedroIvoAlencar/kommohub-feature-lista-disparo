-- Histórico de etapa (migration 029). Quem grava é o trigger de conversations;
-- daqui só sai o aviso de quem está movendo e a leitura.

-- DefinirAutorDoMovimentoV1 diz ao trigger quem move o lead nesta transação.
-- É local (o true do set_config): some no fim da transação e não passa para o
-- próximo uso da conexão do pool. Fora de transação, não vale para nada.
-- name: DefinirAutorDoMovimentoV1 :exec
SELECT set_config('kommohub.origem_etapa', @origem::text, true),
       set_config('kommohub.usuario_etapa', @usuario::text, true);

-- ListarMovimentosDaConversaV1 traz o caminho do lead no funil, do mais
-- recente ao mais antigo, com o nome de quem moveu pelo painel.
-- name: ListarMovimentosDaConversaV1 :many
SELECT m.id, m.funil_de, m.etapa_de, m.funil_para, m.etapa_para, m.origem, m.em,
       coalesce(u.name, '')::text AS usuario_nome
FROM movimentos_de_etapa m
LEFT JOIN users u ON u.id = m.user_id
WHERE m.account_id = @account_id AND m.conversation_id = @conversation_id
ORDER BY m.em DESC, m.id DESC
LIMIT 100;
