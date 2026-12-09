-- Fila e ritmo dos envios automáticos (migration 017).
--
-- Os instantes entram por parâmetro (agora), nunca now(): o despachante é
-- testado com relógio falso, e o ritmo só é verdade se o SQL usar o mesmo
-- relógio que a decisão.

-- EnfileirarEnvioV1 é idempotente pela chave: a rotina que roda de novo não
-- duplica o passo. Sem linha devolvida = já estava na fila.
-- name: EnfileirarEnvioV1 :one
INSERT INTO envios_automaticos (account_id, numero, conversation_id, origem, referencia, chave, texto, prioridade, criado_em)
VALUES (@account_id, @numero, @conversation_id, @origem, @referencia, @chave, @texto, @prioridade, @agora)
ON CONFLICT (chave) DO NOTHING
RETURNING *;

-- UltimaFalaDoLeadV1: quando o lead escreveu pela última vez — é o que separa
-- responder quem está conversando (prioridade 0) de puxar conversa (1).
-- Sem linha = o lead nunca escreveu.
-- Comentário num post do Instagram não conta: é público, e não abre a janela
-- de conversa do Direct.
-- name: UltimaFalaDoLeadV1 :one
SELECT created_at FROM messages
WHERE conversation_id = @conversation_id AND account_id = @account_id AND author = 'lead' AND type <> 'comment'
ORDER BY created_at DESC
LIMIT 1;

-- NumerosComFilaV1: onde há o que despachar. Cross-tenant: é o despachante.
-- name: NumerosComFilaV1 :many
SELECT DISTINCT account_id, numero FROM envios_automaticos WHERE status = 'fila';

-- GarantirRitmoDoNumeroV1 cria o ritmo com os padrões na primeira vez.
-- name: GarantirRitmoDoNumeroV1 :one
INSERT INTO ritmo_dos_numeros (account_id, numero) VALUES (@account_id, @numero)
ON CONFLICT (account_id, numero) DO UPDATE SET account_id = excluded.account_id
RETURNING *;

-- name: EnviosDasUltimas24hV1 :many
SELECT enviado_em::timestamptz FROM envios_automaticos
WHERE account_id = @account_id AND numero = @numero AND status = 'enviado'
  AND enviado_em > @desde AND enviado_em <= @agora;

-- ProximoDaFilaV1 espia quem é o próximo: responder quem está conversando vem
-- antes de puxar conversa, e dentro disso a ordem de chegada.
-- name: ProximoDaFilaV1 :one
SELECT * FROM envios_automaticos
WHERE account_id = @account_id AND numero = @numero AND status = 'fila'
ORDER BY prioridade, criado_em, id
LIMIT 1;

-- ReivindicarVezDoNumeroV1 é a trava do ritmo: só um processo consegue
-- avançar proximo_envio_em a partir de um valor vencido.
-- name: ReivindicarVezDoNumeroV1 :one
UPDATE ritmo_dos_numeros SET proximo_envio_em = @proximo, atualizado_em = @agora
WHERE account_id = @account_id AND numero = @numero
  AND (proximo_envio_em IS NULL OR proximo_envio_em <= @agora)
  AND (pausado_ate IS NULL OR pausado_ate <= @agora)
RETURNING *;

-- DevolverVezDoNumeroV1: a vez foi reivindicada mas nada saiu (o item foi
-- cancelado na conferência final) — o número não precisa esperar um intervalo.
-- name: DevolverVezDoNumeroV1 :exec
UPDATE ritmo_dos_numeros SET proximo_envio_em = @agora
WHERE account_id = @account_id AND numero = @numero;

-- ReivindicarEnvioV1 tira o item da fila com lease. SKIP LOCKED: outro
-- processo olhando o mesmo item passa ao largo em vez de esperar.
-- name: ReivindicarEnvioV1 :one
UPDATE envios_automaticos SET status = 'enviando', lease_ate = @lease_ate
WHERE id = (
  SELECT e.id FROM envios_automaticos e
  WHERE e.account_id = @account_id AND e.numero = @numero AND e.status = 'fila'
  ORDER BY e.prioridade, e.criado_em, e.id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: ConcluirEnvioV1 :exec
UPDATE envios_automaticos
SET status = @status, motivo = @motivo, mensagem_externa = @mensagem_externa,
    enviado_em = sqlc.narg('enviado_em'), lease_ate = NULL
WHERE id = @id AND account_id = @account_id;

-- EnviosIncertosV1: o processo caiu com o item em 'enviando'. Não se sabe se
-- saiu — e reenviar é o pior dos erros (o lead recebe duas vezes). Vira
-- 'incerto' e fica visível; ninguém reenvia.
-- name: EnviosIncertosV1 :many
UPDATE envios_automaticos
SET status = 'incerto', lease_ate = NULL,
    motivo = 'O envio foi interrompido e não sabemos se a mensagem saiu. Não reenviamos para o lead não receber duas vezes.'
WHERE status = 'enviando' AND lease_ate < @agora
RETURNING account_id, conversation_id;

-- RegistrarResultadoDoNumeroV1: sucesso zera a sequência de falhas; falha
-- soma, e na terceira seguida o número pausa.
-- name: RegistrarResultadoDoNumeroV1 :one
UPDATE ritmo_dos_numeros SET
  falhas_seguidas = CASE WHEN @sucesso::boolean THEN 0 ELSE falhas_seguidas + 1 END,
  pausado_ate = CASE WHEN NOT @sucesso::boolean AND falhas_seguidas + 1 >= @falhas_para_pausar::int
                     THEN @pausar_ate::timestamptz ELSE pausado_ate END,
  pausa_motivo = CASE WHEN NOT @sucesso::boolean AND falhas_seguidas + 1 >= @falhas_para_pausar::int
                      THEN @motivo_da_pausa::text ELSE pausa_motivo END,
  atualizado_em = @agora
WHERE account_id = @account_id AND numero = @numero
RETURNING *;

-- CancelarFilaDaConversaV1: a conversa foi apagada ou o lead pediu para parar
-- — o que estava na fila para ela não sai.
-- name: CancelarFilaDaConversaV1 :execrows
UPDATE envios_automaticos SET status = 'cancelado', motivo = @motivo
WHERE account_id = @account_id AND conversation_id = @conversation_id AND status = 'fila';

-- PosicaoNaFilaV1: quantos saem antes deste — é o que dá a previsão.
-- name: PosicaoNaFilaV1 :one
SELECT count(*) FROM envios_automaticos
WHERE account_id = @account_id AND numero = @numero AND status = 'fila'
  AND (prioridade, criado_em, id) < (@prioridade::smallint, @criado_em::timestamptz, @id::uuid);

-- name: StatusDoNumeroV1 :one
SELECT status FROM whatsapp_instances WHERE id = @id AND account_id = @account_id;

-- LimparEnviosAntigosV1: a fila guarda o texto enviado, que é dado do lead.
-- Trinta dias depois, o que já terminou sai (o ritmo só olha as últimas 24h).
-- name: LimparEnviosAntigosV1 :execrows
DELETE FROM envios_automaticos
WHERE status IN ('enviado', 'falhou', 'cancelado', 'incerto') AND criado_em < @antes_de;

-- ConsentimentoDaConversaV1: a regra de quem pode receber mensagem proativa.
-- 'authorized': escreveu para a conta ou foi marcado autorizado (planilha,
-- cadastro); 'opted_out': mandou a palavra de parar e não escreveu depois;
-- senão 'not_authorized'. A MESMA expressão está em cadastro.sql
-- (ListarLeadsV1/BuscarLeadV1) — mudou aqui, muda lá.
-- name: ConsentimentoDaConversaV1 :one
SELECT (CASE
    WHEN c.optout_em IS NOT NULL
         AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment' AND m.created_at > c.optout_em)
         AND (c.contato_autorizado_em IS NULL OR c.contato_autorizado_em <= c.optout_em)
      THEN 'opted_out'
    WHEN c.contato_autorizado_em IS NOT NULL
         OR EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id AND m.author = 'lead' AND m.type <> 'comment')
      THEN 'authorized'
    ELSE 'not_authorized'
  END)::text AS consentimento
FROM conversations c
WHERE c.id = @id AND c.account_id = @account_id;

-- MarcarOptoutV1: o lead mandou a palavra de parar. Relógio do BANCO, o mesmo
-- de messages.created_at: com o da aplicação, uma diferença de milissegundos
-- faria a própria mensagem de parar contar como "escreveu depois".
-- name: MarcarOptoutV1 :exec
UPDATE conversations SET optout_em = now() WHERE id = @id AND account_id = @account_id;

-- AutorizarContatoV1 marca (ou tira) a autorização dada fora da conversa.
-- name: AutorizarContatoV1 :exec
UPDATE conversations SET
  contato_autorizado_em = CASE WHEN @autorizar::boolean THEN @agora::timestamptz ELSE NULL END,
  contato_autorizado_origem = CASE WHEN @autorizar::boolean THEN @origem::text ELSE '' END
WHERE id = @id AND account_id = @account_id;

-- ---------------------------------------------------------------- painel

-- BuscarRitmoDoNumeroV1: só lê. Sem linha, o número nunca enviou nem foi
-- configurado, e valem os padrões (ritmo.Padrao, os mesmos da tabela).
-- name: BuscarRitmoDoNumeroV1 :one
SELECT * FROM ritmo_dos_numeros WHERE account_id = @account_id AND numero = @numero;

-- name: GuardarRitmoDoNumeroV1 :one
INSERT INTO ritmo_dos_numeros (account_id, numero, intervalo_min_s, intervalo_max_s, teto_hora, teto_dia,
                               janela_inicio_min, janela_fim_min, dias)
VALUES (@account_id, @numero, @intervalo_min_s, @intervalo_max_s, @teto_hora, @teto_dia,
        @janela_inicio_min, @janela_fim_min, @dias::int[])
ON CONFLICT (account_id, numero) DO UPDATE SET
  intervalo_min_s = excluded.intervalo_min_s, intervalo_max_s = excluded.intervalo_max_s,
  teto_hora = excluded.teto_hora, teto_dia = excluded.teto_dia,
  janela_inicio_min = excluded.janela_inicio_min, janela_fim_min = excluded.janela_fim_min,
  dias = excluded.dias, atualizado_em = now()
RETURNING *;

-- RetomarNumeroV1 tira a pausa e zera as falhas: quem retoma olhou o problema.
-- name: RetomarNumeroV1 :exec
UPDATE ritmo_dos_numeros SET pausado_ate = NULL, pausa_motivo = '', falhas_seguidas = 0, atualizado_em = now()
WHERE account_id = @account_id AND numero = @numero;

-- PausarNumeroAteV1 pausa o número, a não ser que ele já esteja pausado até
-- depois disso. Sem linha afetada = já estava: não se avisa a equipe de novo.
-- name: PausarNumeroAteV1 :execrows
UPDATE ritmo_dos_numeros SET pausado_ate = @ate, pausa_motivo = @motivo, atualizado_em = now()
WHERE account_id = @account_id AND numero = @numero
  AND (pausado_ate IS NULL OR pausado_ate < @ate);

-- NumeroDoUltimoProativoV1: por qual número saiu a última mensagem que puxou
-- conversa com este lead. Sem linha = o pedido para parar não veio de envio
-- automático nosso.
-- name: NumeroDoUltimoProativoV1 :one
SELECT numero FROM envios_automaticos
WHERE account_id = @account_id AND conversation_id = @conversation_id AND status = 'enviado' AND prioridade = 1
ORDER BY enviado_em DESC
LIMIT 1;

-- OptoutsDepoisDosProativosV1: dos últimos 50 envios que puxaram conversa
-- por este número, quantos leads pediram para parar depois de recebê-los.
-- name: OptoutsDepoisDosProativosV1 :one
WITH ultimos AS (
  SELECT e.conversation_id, e.enviado_em FROM envios_automaticos e
  WHERE e.account_id = @account_id AND e.numero = @numero AND e.status = 'enviado' AND e.prioridade = 1
  ORDER BY e.enviado_em DESC
  LIMIT 50
)
SELECT count(DISTINCT u.conversation_id)::int FROM ultimos u
JOIN conversations c ON c.id = u.conversation_id
WHERE c.optout_em IS NOT NULL AND c.optout_em > u.enviado_em;

-- FaixasComFilaDaContaV1: números com algo esperando a vez — inclui o de um
-- número já removido, que a tela precisa mostrar para não esconder fila.
-- name: FaixasComFilaDaContaV1 :many
SELECT DISTINCT numero FROM envios_automaticos WHERE account_id = @account_id AND status = 'fila';

-- name: ContarNaFilaDoNumeroV1 :one
SELECT count(*)::int FROM envios_automaticos
WHERE account_id = @account_id AND numero = @numero AND status = 'fila';

-- ListarFilaDeEnviosV1: o que espera a vez primeiro, na ordem em que sai (a
-- mesma de ReivindicarEnvioV1), com quantos saem antes pelo mesmo número;
-- depois o que terminou, do mais recente para o mais antigo.
-- name: ListarFilaDeEnviosV1 :many
SELECT e.id, e.numero, e.conversation_id, coalesce(c.name, '')::text AS conversa_nome, e.origem, e.prioridade,
       e.texto, e.status, e.motivo, e.criado_em, e.enviado_em,
       CASE WHEN e.status = 'fila' THEN (
         SELECT count(*) FROM envios_automaticos f
         WHERE f.account_id = e.account_id AND f.numero = e.numero AND f.status = 'fila'
           AND (f.prioridade, f.criado_em, f.id) < (e.prioridade, e.criado_em, e.id)
       ) ELSE 0 END::int AS a_frente
FROM envios_automaticos e
JOIN conversations c ON c.id = e.conversation_id
WHERE e.account_id = @account_id
  AND (sqlc.narg('numero')::text IS NULL OR e.numero = sqlc.narg('numero')::text)
  AND (cardinality(@situacoes::text[]) = 0 OR e.status = ANY(@situacoes::text[]))
ORDER BY (e.status = 'fila') DESC,
         CASE WHEN e.status = 'fila' THEN e.prioridade ELSE 0 END,
         CASE WHEN e.status = 'fila' THEN e.criado_em END,
         coalesce(e.enviado_em, e.criado_em) DESC,
         e.id
LIMIT @lim OFFSET @desloc;

-- name: ContarFilaDeEnviosV1 :one
SELECT count(*) FROM envios_automaticos e
WHERE e.account_id = @account_id
  AND (sqlc.narg('numero')::text IS NULL OR e.numero = sqlc.narg('numero')::text)
  AND (cardinality(@situacoes::text[]) = 0 OR e.status = ANY(@situacoes::text[]));
