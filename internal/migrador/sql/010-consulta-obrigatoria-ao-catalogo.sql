-- A consulta obrigatória ao catálogo MCP antes de a IA responder.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Esta coluna existe na produção desde o commit a1c29ae, mas foi aplicada sem
-- DDL registrada — é uma das diferenças que a comparação "instalação nova ×
-- produção" achou quando o migrador nasceu. Ligada por padrão: é o que a
-- produção tem.

ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS mcp_consulta_obrigatoria boolean DEFAULT true NOT NULL;
