-- Fala automática do canal deixa de ser regra e vira opção por conta.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Desde 16/10/2026 (cf3d58d), uma fala nossa repetida em outras conversas
-- contava como robô — o Salesbot do Kommo — e não tirava a IA. Valia para
-- todas as contas, e engolia a resposta pronta da equipe: na Sonhar, "Dados
-- para entrega… CPF" e a chave PIX saem do celular de quem atende, e a IA
-- seguia falando junto. Agora a regra é a de sempre — fala da equipe pausa a
-- IA — e só a conta que tem robô no mesmo número liga a exceção.

ALTER TABLE public.ai_agents
    ADD COLUMN IF NOT EXISTS ignorar_fala_automatica boolean DEFAULT false NOT NULL;
