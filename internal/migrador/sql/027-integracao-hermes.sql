-- O Hermes como integração: os modelos da própria ZielHub (o LiteLLM do
-- ambiente zielhub) como terceiro provedor de IA, ligado pela página de
-- integrações.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Diferente do Mercado Livre e da OLX, o Hermes não tem serviço próprio nem
-- contas conectadas: ligar é só a linha em integracoes_ativas. A conta pode
-- guardar a própria chave virtual do LiteLLM (hermes_key), para o gasto dela
-- ser medido à parte; sem ela, vale a da instalação.
ALTER TABLE public.integracoes_ativas DROP CONSTRAINT IF EXISTS integracoes_ativas_integracao_check;
ALTER TABLE public.integracoes_ativas ADD CONSTRAINT integracoes_ativas_integracao_check
    CHECK ((integracao = ANY (ARRAY['mercadolivre'::text, 'olx'::text, 'hermes'::text])));

ALTER TABLE public.credentials DROP CONSTRAINT IF EXISTS credentials_kind_check;
ALTER TABLE public.credentials ADD CONSTRAINT credentials_kind_check
    CHECK ((kind = ANY (ARRAY['kommo_token'::text, 'uazapi_instance'::text, 'openai_key'::text, 'uazapi_url'::text, 'uazapi_token'::text, 'mcp_produtos_url'::text, 'mcp_produtos_token'::text, 'elevenlabs_key'::text, 'deepseek_key'::text, 'instagram_app_id'::text, 'instagram_app_secret'::text, 'meta_app_secret'::text, 'instagram_verify_token'::text, 'hermes_key'::text])));
