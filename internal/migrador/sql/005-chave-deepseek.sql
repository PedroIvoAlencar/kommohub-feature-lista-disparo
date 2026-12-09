-- DeepSeek como segundo provedor do agente: um kind novo em credentials para a
-- chave da DeepSeek de cada conta, cifrada como as demais.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente. Precisa estar aplicada
-- antes de a API nova subir — sem ela, salvar a chave dá 500 no CHECK —, e é o
-- migrador, rodando antes da troca das tasks, que garante isso.
--
-- Nenhuma conta muda de comportamento com este DDL: a DeepSeek só é usada por
-- quem escolher um modelo deepseek-* no agente. O CHECK é trocado por
-- DROP+ADD porque CHECK não tem ADD VALUE; a validação re-varre a tabela, que
-- é pequena (uma linha por credencial por conta).

ALTER TABLE public.credentials DROP CONSTRAINT IF EXISTS credentials_kind_check;
ALTER TABLE public.credentials ADD CONSTRAINT credentials_kind_check
    CHECK ((kind = ANY (ARRAY['kommo_token'::text, 'uazapi_instance'::text, 'openai_key'::text, 'uazapi_url'::text, 'uazapi_token'::text, 'mcp_produtos_url'::text, 'mcp_produtos_token'::text, 'elevenlabs_key'::text, 'deepseek_key'::text])));
