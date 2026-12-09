-- Em quais etapas do funil o agente responde.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Era o `varredura -ddl-etapas-agente`. Vazio é "responde em qualquer etapa",
-- que é o comportamento de antes — nenhuma conta muda com esta migration.

ALTER TABLE public.ai_agents ADD COLUMN IF NOT EXISTS allowed_stages uuid[] DEFAULT '{}'::uuid[] NOT NULL;
