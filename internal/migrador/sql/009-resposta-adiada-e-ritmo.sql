-- Responder na abertura do expediente, o ritmo da resposta e o teto de tokens.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Era o `varredura -ddl-resposta-adiada`. Os padrões mantêm o comportamento
-- de sempre: fora do horário não responde, resposta instantânea numa bolha,
-- sem teto.

ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS responder_fora_do_horario boolean DEFAULT false NOT NULL;
ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS ritmo_resposta text DEFAULT 'instantaneo'::text NOT NULL;
ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS max_tokens_resposta integer DEFAULT 0 NOT NULL;
