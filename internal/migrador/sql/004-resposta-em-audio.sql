-- Resposta em áudio: lead que manda nota de voz recebe a resposta do agente
-- como nota de voz sintetizada (ElevenLabs).
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Duas colunas no agente — a flag do espelho (desligada por padrão: nenhuma
-- conta muda de comportamento com este DDL) e a voz escolhida (vazia = voz
-- padrão em português, fixada no código) — e um kind novo em credentials para
-- a chave da ElevenLabs, cifrada como as demais. O CHECK de kinds é trocado
-- por DROP+ADD porque CHECK não tem ADD VALUE; a validação re-varre a tabela,
-- que é pequena (uma linha por credencial por conta) — ainda assim, rodar
-- fora de horário de pico.

ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS responder_com_audio boolean DEFAULT false NOT NULL;
ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS voz_elevenlabs text DEFAULT ''::text NOT NULL;

-- NOT VALID: esta migration nasceu aplicada à mão, antes do migrador. Numa
-- base onde a 005 também já foi aplicada à mão e alguém gravou uma chave da
-- DeepSeek, validar este CHECK (que ainda não conhece deepseek_key) recusaria a
-- linha e travaria o deploy. Sem validar o passado, a 005 — que roda logo em
-- seguida — recria o CHECK completo e validado.
ALTER TABLE public.credentials DROP CONSTRAINT IF EXISTS credentials_kind_check;
ALTER TABLE public.credentials ADD CONSTRAINT credentials_kind_check
    CHECK ((kind = ANY (ARRAY['kommo_token'::text, 'uazapi_instance'::text, 'openai_key'::text, 'uazapi_url'::text, 'uazapi_token'::text, 'mcp_produtos_url'::text, 'mcp_produtos_token'::text, 'elevenlabs_key'::text]))) NOT VALID;
