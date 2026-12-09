-- A Máquina de Vendas: o mapa das etapas nos papéis e os números do painel.
--
-- Os filtros opcionais usam o valor vazio como "todos": funil uuid zero,
-- canal ''. Assim cada consulta tem um plano só, sem SQL montado à mão.

-- name: ListarEtapasDaMaquinaV1 :many
-- Toda etapa de todo funil da conta, com o papel que tem (ou nenhum).
SELECT s.id AS stage_id, s.name AS etapa, s.external_id, p.id AS pipeline_id, p.name AS funil,
       me.papel, me.sugerido
FROM pipeline_stages s
JOIN pipelines p ON p.id = s.pipeline_id
LEFT JOIN maquina_etapas me ON me.account_id = s.account_id AND me.stage_id = s.id
WHERE s.account_id = @account_id
ORDER BY p.sort, p.name, p.id, s.sort, s.name;

-- name: SugerirPapeisDaMaquinaV1 :exec
-- O palpite de quando a Máquina é ligada pela primeira vez: no Kommo, os
-- status 142 e 143 são ganho e perdido em todo funil; a primeira etapa de
-- cada funil é onde o lead entra. O resto fica sem papel até alguém dizer.
-- Conta que já tem mapa não recebe palpite: religar devolve o que estava.
INSERT INTO maquina_etapas (account_id, stage_id, papel, sugerido)
SELECT s.account_id, s.id,
       CASE s.external_id WHEN 142 THEN 'ganho' WHEN 143 THEN 'perdido' ELSE 'novo' END,
       true
FROM pipeline_stages s
WHERE s.account_id = @account_id
  AND NOT EXISTS (SELECT 1 FROM maquina_etapas ja WHERE ja.account_id = @account_id)
  AND (s.external_id IN (142, 143)
       OR s.id = (SELECT pr.id FROM pipeline_stages pr
                  WHERE pr.pipeline_id = s.pipeline_id AND coalesce(pr.external_id, 0) NOT IN (142, 143)
                  ORDER BY pr.sort, pr.name LIMIT 1))
ON CONFLICT (account_id, stage_id) DO NOTHING;

-- name: LimparMapaDaMaquinaV1 :exec
DELETE FROM maquina_etapas WHERE account_id = @account_id;

-- name: GravarPapelDaEtapaV1 :exec
INSERT INTO maquina_etapas (account_id, stage_id, papel, sugerido)
VALUES (@account_id, @stage_id, @papel, false);

-- name: InicioDaMedicaoV1 :one
-- O primeiro movimento registrado na conta: antes dele, o funil não tem
-- histórico, e o painel diz isso em vez de mostrar zero.
SELECT em FROM movimentos_de_etapa WHERE account_id = @account_id ORDER BY em LIMIT 1;

-- name: FunilDaMaquinaV1 :one
-- O funil de coorte: das conversas criadas no período, até onde cada uma
-- chegou. O degrau vem de toda etapa com papel por onde ela passou (o
-- histórico) e da etapa em que está agora (o lead anterior ao histórico, ou
-- movido por um caminho que não deixou rastro, ainda conta onde está).
-- Chegar a Proposta conta como ter passado por Qualificado: o degrau é o
-- maior alcançado. Todo lead criado está, no mínimo, em Novo. Perdido é o
-- lead que está numa etapa de perda agora.
WITH coorte AS (
    SELECT c.id, c.funnel, c.stage
    FROM conversations c
    WHERE c.account_id = @account_id
      AND c.created_at >= @de AND c.created_at <= @ate
      AND (@canal::text = '' OR c.canal = @canal::text)
),
passagens AS (
    SELECT co.id AS conversa, me.papel, s.pipeline_id, false AS atual
    FROM coorte co
    JOIN movimentos_de_etapa m ON m.conversation_id = co.id AND m.account_id = @account_id
    JOIN pipeline_stages s ON s.id = m.etapa_para_id
    JOIN maquina_etapas me ON me.account_id = @account_id AND me.stage_id = s.id
    UNION ALL
    SELECT co.id, me.papel, s.pipeline_id, true
    FROM coorte co
    JOIN pipelines p ON p.account_id = @account_id AND p.name = co.funnel
    JOIN pipeline_stages s ON s.pipeline_id = p.id AND s.name = co.stage
    JOIN maquina_etapas me ON me.account_id = @account_id AND me.stage_id = s.id
),
do_funil AS (
    -- Com um funil escolhido, a coorte é de quem está ou passou por ele.
    SELECT co.id FROM coorte co
    WHERE @funil::uuid = '00000000-0000-0000-0000-000000000000'::uuid
       OR EXISTS (SELECT 1 FROM pipelines p WHERE p.id = @funil::uuid AND p.account_id = @account_id AND p.name = co.funnel)
       OR EXISTS (SELECT 1 FROM passagens pa WHERE pa.conversa = co.id AND pa.pipeline_id = @funil::uuid)
),
por_conversa AS (
    SELECT df.id,
           coalesce(max(CASE pa.papel WHEN 'novo' THEN 1 WHEN 'em_conversa' THEN 2 WHEN 'qualificado' THEN 3
                                      WHEN 'proposta' THEN 4 WHEN 'ganho' THEN 5 END), 1) AS degrau,
           coalesce(bool_or(pa.atual AND pa.papel = 'perdido'), false) AS perdido
    FROM do_funil df
    LEFT JOIN passagens pa ON pa.conversa = df.id
        AND (@funil::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR pa.pipeline_id = @funil::uuid)
    GROUP BY df.id
)
SELECT count(*)::int AS novos,
       (count(*) FILTER (WHERE degrau >= 2))::int AS em_conversa,
       (count(*) FILTER (WHERE degrau >= 3))::int AS qualificados,
       (count(*) FILTER (WHERE degrau >= 4))::int AS propostas,
       (count(*) FILTER (WHERE degrau >= 5))::int AS ganhos,
       (count(*) FILTER (WHERE perdido))::int AS perdidos
FROM por_conversa;

-- name: GanhosDaMaquinaV1 :one
-- Os negócios ganhos no período: a PRIMEIRA entrada da conversa numa etapa
-- de ganho cai no período. Voltar a Ganho depois de sair não conta de novo.
-- A receita é o valor do negócio de cada um; sem valor, entra em sem_valor
-- para o painel dizer quantos ficaram de fora da soma.
WITH entradas AS (
    SELECT m.conversation_id, min(m.em) AS ganhou_em
    FROM movimentos_de_etapa m
    JOIN maquina_etapas me ON me.account_id = m.account_id AND me.stage_id = m.etapa_para_id
    JOIN pipeline_stages s ON s.id = m.etapa_para_id
    WHERE m.account_id = @account_id AND me.papel = 'ganho'
      AND (@funil::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR s.pipeline_id = @funil::uuid)
    GROUP BY m.conversation_id
    HAVING min(m.em) >= @de AND min(m.em) <= @ate
)
SELECT count(*)::int AS ganhos,
       coalesce(sum(c.valor_centavos), 0)::bigint AS valor_centavos,
       (count(*) FILTER (WHERE coalesce(c.valor_centavos, 0) = 0))::int AS sem_valor,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM e.ganhou_em - c.created_at)), 0)::float8 AS mediana_segundos_ate_ganhar
FROM entradas e
JOIN conversations c ON c.id = e.conversation_id AND c.account_id = @account_id
WHERE (@canal::text = '' OR c.canal = @canal::text);

-- name: PrimeiraRespostaDaMaquinaV1 :one
-- Quanto o lead espera: nas conversas da coorte que o LEAD começou, o tempo
-- entre a primeira mensagem dele e a primeira fala da IA ou da equipe. Fala
-- de sistema não é resposta. A conversa sem resposta entra com o tempo que
-- já esperou até o fim do período (ou até agora): deixá-la de fora faria o
-- pior atendimento sumir da mediana.
WITH coorte AS (
    SELECT c.id, c.funnel
    FROM conversations c
    WHERE c.account_id = @account_id
      AND c.created_at >= @de AND c.created_at <= @ate
      AND (@canal::text = '' OR c.canal = @canal::text)
      AND (@funil::uuid = '00000000-0000-0000-0000-000000000000'::uuid
           OR EXISTS (SELECT 1 FROM pipelines p WHERE p.id = @funil::uuid AND p.account_id = @account_id AND p.name = c.funnel)
           OR EXISTS (SELECT 1 FROM movimentos_de_etapa m JOIN pipeline_stages s ON s.id = m.etapa_para_id
                      WHERE m.conversation_id = c.id AND m.account_id = @account_id AND s.pipeline_id = @funil::uuid))
),
primeira AS (
    SELECT co.id, pm.direction, pm.created_at AS chegou
    FROM coorte co
    CROSS JOIN LATERAL (
        SELECT m.direction, m.created_at FROM messages m
        WHERE m.conversation_id = co.id AND m.account_id = @account_id
        ORDER BY m.created_at, m.id LIMIT 1
    ) pm
),
tempos AS (
    SELECT r.author,
           r.created_at IS NULL AS sem_resposta,
           extract(epoch FROM coalesce(r.created_at, least(now(), @ate::timestamptz)) - p.chegou)::float8 AS segundos
    FROM primeira p
    LEFT JOIN LATERAL (
        SELECT m.author, m.created_at FROM messages m
        WHERE m.conversation_id = p.id AND m.account_id = @account_id
          AND m.direction = 'out' AND m.author IN ('ai', 'human') AND m.created_at >= p.chegou
        ORDER BY m.created_at, m.id LIMIT 1
    ) r ON true
    WHERE p.direction = 'in'
)
SELECT count(*)::int AS conversas,
       (count(*) FILTER (WHERE sem_resposta))::int AS sem_resposta,
       (count(*) FILTER (WHERE NOT sem_resposta AND segundos <= 300))::int AS em_5_minutos,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY segundos), 0)::float8 AS mediana_segundos,
       coalesce(percentile_cont(0.9) WITHIN GROUP (ORDER BY segundos), 0)::float8 AS p90_segundos,
       (count(*) FILTER (WHERE author = 'ai'))::int AS pela_ia,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY segundos) FILTER (WHERE author = 'ai'), 0)::float8 AS mediana_ia,
       (count(*) FILTER (WHERE author = 'human'))::int AS pela_equipe,
       coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY segundos) FILTER (WHERE author = 'human'), 0)::float8 AS mediana_equipe
FROM tempos;

-- name: AtualizarValorDaConversaV1 :exec
-- O valor do negócio que veio do Kommo. Só grava quando muda.
UPDATE conversations SET valor_centavos = @valor_centavos::bigint
WHERE id = @id AND account_id = @account_id AND valor_centavos IS DISTINCT FROM @valor_centavos::bigint;
