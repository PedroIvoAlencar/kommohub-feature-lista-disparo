-- Integrações: o lado do núcleo (migration 023). Tokens e caixas de cada
-- plataforma moram no schema do serviço dela; aqui fica quem ligou o quê e o
-- espelho das contas conectadas.

-- name: AtivarIntegracaoV1 :exec
INSERT INTO integracoes_ativas (account_id, integracao, ativada_por)
VALUES (@account_id, @integracao, sqlc.narg('ativada_por'))
ON CONFLICT (account_id, integracao) DO NOTHING;

-- name: DesativarIntegracaoV1 :execrows
DELETE FROM integracoes_ativas WHERE account_id = @account_id AND integracao = @integracao;

-- name: IntegracoesAtivasV1 :many
SELECT * FROM integracoes_ativas WHERE account_id = @account_id ORDER BY ativada_em;

-- name: IntegracaoAtivaV1 :one
SELECT EXISTS (
  SELECT 1 FROM integracoes_ativas WHERE account_id = @account_id AND integracao = @integracao
);

-- GuardarIntegracaoContaV1 é o espelho de um evento de conexão. Apelido e
-- nome só são trocados quando vêm preenchidos (o evento de expiração não os
-- traz), e conectada_em marca a ÚLTIMA vez que a conta ficou conectada. A
-- fonte é a do lead que a conta traz; só vale na criação — depois é do
-- usuário.
-- name: GuardarIntegracaoContaV1 :one
INSERT INTO integracao_contas (account_id, integracao, externo_id, usuario, nome, status, motivo_status, fonte)
VALUES (@account_id, @integracao, @externo_id, @usuario, @nome, @status, @motivo_status, @fonte)
ON CONFLICT (account_id, integracao, externo_id) DO UPDATE SET
  usuario = CASE WHEN excluded.usuario <> '' THEN excluded.usuario ELSE integracao_contas.usuario END,
  nome = CASE WHEN excluded.nome <> '' THEN excluded.nome ELSE integracao_contas.nome END,
  status = excluded.status,
  motivo_status = excluded.motivo_status,
  conectada_em = CASE WHEN excluded.status = 'conectada' AND integracao_contas.status <> 'conectada'
                      THEN now() ELSE integracao_contas.conectada_em END,
  atualizada_em = now()
RETURNING *;

-- name: ListarIntegracaoContasV1 :many
SELECT * FROM integracao_contas
WHERE account_id = @account_id AND integracao = @integracao
ORDER BY conectada_em, id;

-- name: ContarIntegracaoContasConectadasV1 :many
SELECT integracao, count(*)::int AS conectadas FROM integracao_contas
WHERE account_id = @account_id AND status = 'conectada'
GROUP BY integracao;

-- name: BuscarIntegracaoContaV1 :one
SELECT * FROM integracao_contas
WHERE id = @id AND account_id = @account_id AND integracao = @integracao;

-- AjustarIntegracaoContaV1: só o que veio preenchido muda. A etapa do pedido
-- tem um sinal à parte para poder ser LIMPA (null é "não mexe").
-- name: AjustarIntegracaoContaV1 :one
UPDATE integracao_contas SET
  ia_ativa = coalesce(sqlc.narg('ia_ativa'), ia_ativa),
  ia_em_publico = coalesce(sqlc.narg('ia_em_publico'), ia_em_publico),
  fonte = coalesce(sqlc.narg('fonte'), fonte),
  lead_por_pedido = coalesce(sqlc.narg('lead_por_pedido'), lead_por_pedido),
  etapa_do_pedido = CASE WHEN @mexe_na_etapa::boolean THEN sqlc.narg('etapa_do_pedido')::uuid ELSE etapa_do_pedido END,
  catalogo = coalesce(sqlc.narg('catalogo'), catalogo),
  atualizada_em = now()
WHERE id = @id AND account_id = @account_id AND integracao = @integracao
RETURNING *;

-- DesconectarIntegracaoContasV1 marca as contas da integração como
-- desconectadas sem apagá-las: é a linha que liga as conversas à conta, e
-- reconectar o mesmo vendedor as retoma.
-- name: DesconectarIntegracaoContasV1 :execrows
UPDATE integracao_contas SET status = 'desconectada', motivo_status = @motivo_status, atualizada_em = now()
WHERE account_id = @account_id AND integracao = @integracao AND status <> 'desconectada';

-- EventoDeIntegracaoProcessadoV1: o serviço reentrega até receber 2xx. Evento
-- já registrado mas não marcado como processado é de uma entrega que caiu no
-- meio — processa de novo (todo processamento é idempotente).
-- name: EventoDeIntegracaoProcessadoV1 :one
SELECT processed FROM webhook_events WHERE source = 'integracao' AND external_id = @external_id;

-- ContasDoCatalogoV1: as contas conectadas cujos anúncios a IA consulta como
-- catálogo, da integração que entrou primeiro — o agente consulta UM catálogo.
-- name: ContasDoCatalogoV1 :many
SELECT c.integracao, c.externo_id FROM integracao_contas c
WHERE c.account_id = @account_id AND c.catalogo AND c.status = 'conectada'
  AND c.integracao = (
    SELECT p.integracao FROM integracao_contas p
    WHERE p.account_id = c.account_id AND p.catalogo AND p.status = 'conectada'
    ORDER BY p.conectada_em, p.integracao LIMIT 1)
ORDER BY c.externo_id;
