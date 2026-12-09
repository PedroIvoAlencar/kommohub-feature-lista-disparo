-- Importação de leads por planilha. O trabalho mora em lead_imports; cada linha
-- do arquivo, em lead_import_rows; a origem de cada lead, em imported_leads.

-- name: CriarImportacaoV1 :one
INSERT INTO lead_imports (account_id, created_by, file_name, file_sha256, file_content,
                          encoding, delimiter, header_row, columns, warnings, total_rows)
VALUES (@account_id, sqlc.narg('created_by'), @file_name, @file_sha256, @file_content,
        @encoding, @delimiter, @header_row, @columns, @warnings, @total_rows)
RETURNING *;

-- name: BuscarImportacaoV1 :one
SELECT * FROM lead_imports WHERE id = @id AND account_id = @account_id;

-- ListarImportacoesV1 não traz o arquivo: a lista não precisa dele, e 50
-- arquivos de 5 MB não cabem numa resposta.
-- name: ListarImportacoesV1 :many
SELECT id, account_id, created_by, file_name, file_sha256, encoding, delimiter, header_row,
       columns, warnings, mapping, options, plan_hash, status, total_rows, processed, created,
       updated, skipped, failed, lease_until, started_at, finished_at, created_at, updated_at
FROM lead_imports WHERE account_id = @account_id
ORDER BY created_at DESC LIMIT 50;

-- AtualizarLeituraImportacaoV1 grava uma releitura do arquivo. O mapeamento
-- anterior cai junto: as colunas podem ter mudado de lugar.
-- name: AtualizarLeituraImportacaoV1 :one
UPDATE lead_imports SET
  encoding = @encoding, delimiter = @delimiter, header_row = @header_row,
  columns = @columns, warnings = @warnings, total_rows = @total_rows,
  mapping = '[]', options = '{}', plan_hash = '', status = 'draft', updated_at = now()
WHERE id = @id AND account_id = @account_id AND status IN ('draft', 'validated')
RETURNING *;

-- name: SalvarMapeamentoImportacaoV1 :one
UPDATE lead_imports SET
  mapping = @mapping, options = @options, plan_hash = @plan_hash,
  status = 'validated', updated_at = now()
WHERE id = @id AND account_id = @account_id AND status IN ('draft', 'validated')
RETURNING *;

-- ApagarImportacaoV1 descarta o que não está rodando. As linhas vão junto
-- (ON DELETE CASCADE); os leads já criados ficam — imported_leads só perde o
-- vínculo com a importação.
-- name: ApagarImportacaoV1 :execrows
DELETE FROM lead_imports
WHERE id = @id AND account_id = @account_id AND status <> 'running';

-- name: ApagarLinhasImportacaoV1 :exec
DELETE FROM lead_import_rows WHERE import_id = @import_id AND account_id = @account_id;

-- name: InserirLinhasImportacaoV1 :copyfrom
INSERT INTO lead_import_rows (import_id, line_no, account_id, cells)
VALUES (@import_id, @line_no, @account_id, @cells);

-- name: ListarLinhasImportacaoV1 :many
SELECT line_no, cells FROM lead_import_rows
WHERE import_id = @import_id AND account_id = @account_id
ORDER BY line_no;

-- ListarTelefonesDaContaV1 é o mapa telefone → lead da conta, lido UMA vez por
-- prévia/lote em vez de uma busca por linha. O mais antigo primeiro: é nele
-- que o histórico está, a mesma doutrina da ingestão.
-- name: ListarTelefonesDaContaV1 :many
SELECT id, phone, external_lead_id FROM conversations
WHERE account_id = @account_id AND phone <> ''
ORDER BY created_at, id;

-- ============================ execução ============================

-- IniciarImportacaoV1 passa de validada para rodando, amarrada ao plano que
-- foi revisto. O índice único parcial recusa uma segunda execução na mesma
-- conta (erro de unicidade → 409 no handler).
-- name: IniciarImportacaoV1 :one
UPDATE lead_imports SET status = 'running', lease_until = NULL, updated_at = now()
WHERE id = @id AND account_id = @account_id AND status = 'validated' AND plan_hash = @plan_hash
RETURNING *;

-- ReivindicarImportacaoV1 é o lease: só quem o pega processa. A goroutine da
-- API pega na hora; o tick retoma quando o lease venceu (deploy, queda).
-- name: ReivindicarImportacaoV1 :one
UPDATE lead_imports
SET lease_until = now() + interval '2 minutes', started_at = coalesce(started_at, now()), updated_at = now()
WHERE id = @id AND account_id = @account_id AND status = 'running'
  AND (lease_until IS NULL OR lease_until < now())
RETURNING *;

-- name: RenovarLeaseImportacaoV1 :execrows
UPDATE lead_imports SET lease_until = now() + interval '2 minutes', updated_at = now()
WHERE id = @id AND account_id = @account_id AND status = 'running';

-- name: ProximasLinhasPendentesV1 :many
SELECT line_no, cells FROM lead_import_rows
WHERE import_id = @import_id AND account_id = @account_id AND status = 'pending'
ORDER BY line_no
LIMIT @lim;

-- MarcarLinhaImportacaoV1 fecha a linha na MESMA transação que escreveu o
-- lead: se a transação cai, a linha continua pendente e roda de novo — e a
-- escrita dela é idempotente (o lead existente é achado pelo telefone).
-- name: MarcarLinhaImportacaoV1 :exec
UPDATE lead_import_rows SET
  status = @status, phone = @phone, conversation_id = sqlc.narg('conversation_id'),
  problems = @problems, applied = @applied, processed_at = now()
WHERE import_id = @import_id AND line_no = @line_no AND account_id = @account_id;

-- name: SomarContadoresImportacaoV1 :exec
UPDATE lead_imports SET
  processed = processed + @processed, created = created + @created, updated = updated + @updated,
  skipped = skipped + @skipped, failed = failed + @failed, updated_at = now()
WHERE id = @id AND account_id = @account_id;

-- ConcluirImportacaoV1 fecha e solta o arquivo: o relatório sai das linhas.
-- name: ConcluirImportacaoV1 :one
UPDATE lead_imports SET status = 'done', finished_at = now(), lease_until = NULL,
  file_content = '\x'::bytea, updated_at = now()
WHERE id = @id AND account_id = @account_id AND status = 'running'
RETURNING *;

-- name: FalharImportacaoV1 :exec
UPDATE lead_imports SET status = 'failed', finished_at = now(), lease_until = NULL,
  warnings = warnings || jsonb_build_array(@motivo::text), updated_at = now()
WHERE id = @id AND account_id = @account_id AND status = 'running';

-- name: CancelarImportacaoV1 :one
UPDATE lead_imports SET status = 'cancelled', finished_at = now(), lease_until = NULL, updated_at = now()
WHERE id = @id AND account_id = @account_id AND status IN ('draft', 'validated', 'running')
RETURNING *;

-- ListarImportacoesParaRetomarV1 é do tick (cross-tenant): as que estão
-- rodando sem ninguém segurando.
-- name: ListarImportacoesParaRetomarV1 :many
SELECT id, account_id FROM lead_imports
WHERE status = 'running' AND (lease_until IS NULL OR lease_until < now())
ORDER BY updated_at
LIMIT 20;

-- name: CriarConversaImportadaV1 :one
INSERT INTO conversations (account_id, chat_id, name, phone, funnel, stage, human, assignee_user_id)
VALUES (@account_id, '', @name, @phone, @funnel, @stage, @human, sqlc.narg('assignee_user_id'))
RETURNING *;

-- InserirLeadImportadoV1 marca o lead que nasceu no painel sem ter escrito:
-- da planilha (origin 'import') ou cadastrado à mão ('manual', sem import_id).
-- name: InserirLeadImportadoV1 :exec
INSERT INTO imported_leads (conversation_id, account_id, import_id, line_no, card_status, origin)
VALUES (@conversation_id, @account_id, @import_id, @line_no, @card_status, @origin)
ON CONFLICT (conversation_id) DO NOTHING;

-- name: AtualizarNomeConversaV1 :exec
UPDATE conversations SET name = @name
WHERE id = @id AND account_id = @account_id AND name IS DISTINCT FROM @name;

-- name: ListarLinhasImportacaoPorStatusV1 :many
SELECT line_no, phone, status, conversation_id, problems FROM lead_import_rows
WHERE import_id = @import_id AND account_id = @account_id
  AND (@status::text = '' OR status = @status)
ORDER BY line_no
LIMIT @lim OFFSET @deslocamento;

-- name: ContarLinhasImportacaoPorStatusV1 :one
SELECT count(*) FROM lead_import_rows
WHERE import_id = @import_id AND account_id = @account_id
  AND (@status::text = '' OR status = @status);

-- name: RelatorioImportacaoV1 :many
SELECT line_no, cells, status, problems FROM lead_import_rows
WHERE import_id = @import_id AND account_id = @account_id
ORDER BY line_no;

-- ---------------------------------------------------------------- primeiro contato

-- ReivindicarPrimeiroContatoV1 marca o dia em que o lead importado escreveu.
-- O `IS NULL` faz dele um evento único: duas mensagens simultâneas, só uma
-- recebe a linha de volta.
-- name: ReivindicarPrimeiroContatoV1 :one
UPDATE imported_leads SET first_contact_at = now()
WHERE conversation_id = @conversation_id AND account_id = @account_id AND first_contact_at IS NULL
RETURNING *;

-- ReivindicarCardDoImportadoV1 conta uma tentativa de abrir/vincular o card.
-- Só depois do primeiro contato, só enquanto falta card, e no máximo 5 vezes:
-- um Kommo que recusa sempre não pode ser martelado a cada mensagem.
-- name: ReivindicarCardDoImportadoV1 :one
UPDATE imported_leads SET card_attempts = card_attempts + 1
WHERE conversation_id = @conversation_id AND account_id = @account_id
  AND first_contact_at IS NOT NULL
  AND card_status IN ('pending', 'failed') AND card_attempts < 5
RETURNING *;

-- name: ConcluirCardDoImportadoV1 :exec
UPDATE imported_leads SET card_status = @card_status, card_error = @card_error
WHERE conversation_id = @conversation_id AND account_id = @account_id;

-- AdotarGrafiaDoWhatsAppV1: a partir do primeiro contato, o telefone é o que o
-- WhatsApp usa (é por ele que a resposta sai), e o nome do WhatsApp substitui
-- o nome provisório — que a importação só põe igual ao telefone quando a
-- planilha não trazia nome. Nome escrito na planilha nunca é trocado.
-- name: AdotarGrafiaDoWhatsAppV1 :one
UPDATE conversations
SET phone = @phone,
    name = CASE WHEN @nome_whatsapp::text <> '' AND name = phone THEN @nome_whatsapp::text ELSE name END
WHERE id = @id AND account_id = @account_id
RETURNING *;

-- VincularCardDaConversaV1 só grava onde ainda não há card: se o webhook do
-- Kommo ou a varredura ligaram outro no meio do caminho, o deles fica.
-- name: VincularCardDaConversaV1 :execrows
UPDATE conversations SET external_lead_id = @external_lead_id
WHERE id = @id AND account_id = @account_id AND external_lead_id IS NULL;

-- EtapaExternaPorNomesV1 traduz o funil/etapa da conversa (por nome, como a
-- conversa guarda) para o par de ids do Kommo.
-- name: EtapaExternaPorNomesV1 :one
SELECT p.external_id::bigint AS funil_externo, e.external_id::bigint AS etapa_externa
FROM pipeline_stages e
JOIN pipelines p ON p.id = e.pipeline_id AND p.account_id = e.account_id
WHERE e.account_id = @account_id AND p.name = @funil AND e.name = @etapa
  AND p.external_id IS NOT NULL AND e.external_id IS NOT NULL
LIMIT 1;

-- ValoresParaOCardV1: o que a ficha local tem nos campos que existem no Kommo.
-- A entidade diz para onde cada um vai: campo de lead no card, de contato no
-- contato (e de empresa, que o painel não edita, fica de fora).
-- name: ValoresParaOCardV1 :many
SELECT f.id, f.name, f.field_type, f.enums, f.entity, f.external_id::bigint AS external_id, v.value
FROM custom_field_values v
JOIN custom_fields f ON f.id = v.field_id AND f.account_id = v.account_id
WHERE v.conversation_id = @conversation_id AND v.account_id = @account_id
  AND f.external_id IS NOT NULL AND v.value <> ''
ORDER BY f.external_id;

-- ---------------------------------------------------------------- faxina

-- ExpirarImportacoesAbandonadasV1: rascunho ou prévia esquecidos por 7 dias
-- expiram, e o arquivo e as linhas — dado pessoal que ninguém vai usar — saem
-- junto. Cross-tenant: é a faxina da plataforma, no tick.
-- name: ExpirarImportacoesAbandonadasV1 :one
WITH expiradas AS (
  UPDATE lead_imports SET status = 'expired', file_content = '\x'::bytea, updated_at = now()
  WHERE status IN ('draft', 'validated') AND created_at < now() - interval '7 days'
  RETURNING id
), apagadas AS (
  DELETE FROM lead_import_rows WHERE import_id IN (SELECT id FROM expiradas) RETURNING 1
)
SELECT (SELECT count(*) FROM expiradas)::int AS importacoes, (SELECT count(*) FROM apagadas)::int AS linhas;

-- LimparPlanilhasAntigasV1: 30 dias depois do fim, a planilha original sai
-- (células de cada linha e o arquivo). Fica o resultado — status, telefone
-- canônico e o problema de cada linha — que é o que o histórico mostra.
-- (A concluída já perde o arquivo ao terminar; cancelada e com erro, não.
-- Por isso as duas escritas filtram cada uma o que ainda falta — a faxina
-- roda a cada tick e não pode regravar o que já está limpo.)
-- name: LimparPlanilhasAntigasV1 :one
WITH antigas AS (
  SELECT id FROM lead_imports
  WHERE status IN ('done', 'cancelled', 'failed')
    AND coalesce(finished_at, updated_at) < now() - interval '30 days'
), arquivos AS (
  UPDATE lead_imports SET file_content = '\x'::bytea
  WHERE id IN (SELECT id FROM antigas) AND octet_length(file_content) > 0
  RETURNING 1
), limpas AS (
  UPDATE lead_import_rows SET cells = '[]'::jsonb
  WHERE import_id IN (SELECT id FROM antigas) AND cells <> '[]'::jsonb
  RETURNING 1
)
SELECT (SELECT count(*) FROM limpas)::int AS linhas;
