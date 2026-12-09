-- O pós-venda: o pacote de cada venda e as mensagens que saíram daqui.

-- name: BuscarPacote :one
SELECT * FROM integracao_mercadolivre.pacotes WHERE pack_id = @pack_id;

-- name: GuardarPacote :exec
INSERT INTO integracao_mercadolivre.pacotes (pack_id, comprador_id, apelido, pedido_id, item_id, titulo, total, moeda)
VALUES (@pack_id, @comprador_id, @apelido, @pedido_id, @item_id, @titulo, @total, @moeda)
ON CONFLICT (pack_id) DO UPDATE SET comprador_id = EXCLUDED.comprador_id, apelido = EXCLUDED.apelido,
  pedido_id = EXCLUDED.pedido_id, item_id = EXCLUDED.item_id, titulo = EXCLUDED.titulo,
  total = EXCLUDED.total, moeda = EXCLUDED.moeda, atualizado_em = now();

-- MensagemNossaNoFio diz se a mensagem do vendedor que apareceu no pacote
-- saiu daqui: pelo id, ou — a notificação pode chegar antes de a chamada
-- voltar com o id — pelo texto de um envio que ainda está saindo.
-- name: MensagemNossaNoFio :one
SELECT EXISTS (
  SELECT 1 FROM integracao_mercadolivre.envios
  WHERE conexao_id = @conexao_id AND thread_tipo = @thread_tipo AND thread_id = @thread_id
    AND (id_externo = @id_externo
         OR (status = 'enviando' AND btrim(texto) = btrim(@texto::text) AND criado_em > now() - interval '10 minutes'))
)::boolean AS nossa;
