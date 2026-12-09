-- Agente de IA e versões do prompt.

-- name: BuscarAgenteV1 :one
SELECT * FROM ai_agents WHERE account_id = @account_id;

-- name: ListarVersoesAgenteV1 :many
SELECT * FROM agent_prompt_versions
WHERE account_id = @account_id
ORDER BY created_at DESC;

-- ============================ escrita ============================

-- AtualizarAgenteV1 é parcial: só mexe no que veio.
-- name: AtualizarAgenteV1 :one
UPDATE ai_agents SET
    model = coalesce(sqlc.narg('model'), model),
    temperature = coalesce(sqlc.narg('temperature'), temperature),
    system_prompt = coalesce(sqlc.narg('system_prompt'), system_prompt),
    debounce_seconds = coalesce(sqlc.narg('debounce_seconds'), debounce_seconds),
    max_tool_calls = coalesce(sqlc.narg('max_tool_calls'), max_tool_calls),
    business_start = coalesce(sqlc.narg('business_start'), business_start),
    business_end = coalesce(sqlc.narg('business_end'), business_end),
    timezone = coalesce(sqlc.narg('timezone'), timezone),
    active = coalesce(sqlc.narg('active'), active),
    opt_out_words = coalesce(sqlc.narg('opt_out_words')::text[], opt_out_words),
    -- Lista vazia PRECISA ser um valor gravável — é como se desfaz a restrição
    -- depois de configurada. sqlc.narg com coalesce trata []uuid{} (não nil)
    -- como "veio, grava", e só null (campo omitido no JSON) preserva o atual.
    allowed_stages = coalesce(sqlc.narg('allowed_stages')::uuid[], allowed_stages),
    responder_fora_do_horario = coalesce(sqlc.narg('responder_fora_do_horario'), responder_fora_do_horario),
    ritmo_resposta = coalesce(sqlc.narg('ritmo_resposta'), ritmo_resposta),
    max_tokens_resposta = coalesce(sqlc.narg('max_tokens_resposta'), max_tokens_resposta),
    ignorar_fala_automatica = coalesce(sqlc.narg('ignorar_fala_automatica'), ignorar_fala_automatica),
    updated_at = now()
WHERE account_id = @account_id
RETURNING *;

-- DefinirConsultaObrigatoriaMCPV1 liga/desliga a consulta forçada ao catálogo
-- de produtos externo — com ela ligada, a primeira chamada de todo turno é
-- obrigada a ser buscar_produtos (tool_choice), e a IA só responde depois de
-- olhar o catálogo.
-- name: DefinirConsultaObrigatoriaMCPV1 :exec
UPDATE ai_agents SET mcp_consulta_obrigatoria = @valor, updated_at = now() WHERE account_id = @account_id;

-- name: SalvarToolsAgenteV1 :one
UPDATE ai_agents SET tools = @tools, updated_at = now() WHERE account_id = @account_id RETURNING *;

-- name: DefinirPromptAtualV1 :one
UPDATE ai_agents SET system_prompt = @system_prompt, current_version = @current_version, updated_at = now()
WHERE account_id = @account_id RETURNING *;

-- name: CriarVersaoAgenteV1 :one
INSERT INTO agent_prompt_versions (account_id, version, note, body, author)
VALUES (@account_id, @version, @note, @body, @author) RETURNING *;

-- name: BuscarVersaoAgenteV1 :one
SELECT * FROM agent_prompt_versions WHERE id = @id AND account_id = @account_id;

-- name: ContarVersoesAgenteV1 :one
SELECT count(*) FROM agent_prompt_versions WHERE account_id = @account_id;

-- GarantirAgenteV1 devolve o agente da conta, criando-o com os padrões do
-- schema se ainda não existir.
--
-- Na v1 a linha de ai_agents já vinha pronta para toda conta: quem a criava era
-- o sistema antigo, fora daqui. Numa instalação nova ninguém cria, e a conta
-- nasce sem agente — o painel leva 500 em GET /agent, e salvar também não
-- resolve, porque TODA escrita do agente é UPDATE e não acha linha para mexer.
--
-- O DO UPDATE aparentemente inútil existe para o RETURNING trazer a linha
-- sempre: com DO NOTHING ele volta vazio justamente quando a linha já existe.
-- name: GarantirAgenteV1 :one
INSERT INTO ai_agents (account_id) VALUES (@account_id)
ON CONFLICT (account_id) DO UPDATE SET account_id = ai_agents.account_id
RETURNING *;

-- ReivindicarTurnoV1 dá a UM processo o direito de responder a esta mensagem.
--
-- Devolve 1 para quem ganhou e 0 para quem perdeu. O guarda em memória não
-- basta: durante um deploy rolante há dois processos no ar por cerca de um
-- minuto, cada um com seu mapa, e os dois respondiam a mesma mensagem.
--
-- A cláusula de idade reabre a reivindicação depois de 5 minutos. Sem ela, um
-- processo que morresse no meio do turno deixaria aquela mensagem sem resposta
-- para sempre; 5 min cobrem com folga o teto de 2 min do turno.
-- name: ReivindicarTurnoV1 :execrows
INSERT INTO agent_turn_claims (conversation_id, inbound_message_id)
VALUES (@conversation_id, @inbound_message_id)
ON CONFLICT (conversation_id, inbound_message_id) DO UPDATE
SET claimed_at = now()
WHERE agent_turn_claims.claimed_at < now() - interval '5 minutes';

-- LimparReivindicacoesV1 tira o que já não serve. Roda no tick; a tabela é de
-- trabalho, não de histórico.
-- name: LimparReivindicacoesV1 :execrows
DELETE FROM agent_turn_claims WHERE claimed_at < now() - interval '1 day';

-- DefinirRespostaEmAudioV1 grava a flag do espelho de áudio e/ou a voz, num
-- patch parcial: nulo mantém o que está. Vive fora do UPDATE geral do agente
-- porque quem grava é a tela de Configurações (junto da chave da ElevenLabs),
-- não a tela do Agente — o mesmo arranjo da consulta obrigatória do MCP.
-- name: DefinirRespostaEmAudioV1 :exec
UPDATE ai_agents SET
  responder_com_audio = coalesce(sqlc.narg('responder_com_audio'), responder_com_audio),
  voz_elevenlabs      = coalesce(sqlc.narg('voz_elevenlabs'), voz_elevenlabs),
  updated_at = now()
WHERE account_id = @account_id;
