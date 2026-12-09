-- Um turno de IA por mensagem do lead, mesmo com dois processos no ar.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- O guarda de "turno em voo" vive num mapa DENTRO do processo. Durante um
-- deploy rolante o ECS sobe a task nova e só depois drena a antiga: por cerca
-- de um minuto há DOIS processos servindo o mesmo webhook, cada um com seu
-- mapa. Os dois esperam o debounce, os dois conferem "a última mensagem é do
-- lead?", os dois veem que sim, e os dois respondem. O lead recebe a mesma
-- resposta duas vezes.
--
-- Sem Redis (a pilha enxuta não tem) o banco é a única coisa compartilhada, e
-- esta tabela é o cadeado: a chave primária faz o segundo processo perder a
-- corrida na hora de reivindicar, ANTES de gastar uma chamada ao modelo.

CREATE TABLE IF NOT EXISTS public.agent_turn_claims (
    conversation_id   uuid NOT NULL,
    inbound_message_id uuid NOT NULL,
    claimed_at        timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (conversation_id, inbound_message_id)
);

-- Para a limpeza periódica não varrer a tabela inteira.
CREATE INDEX IF NOT EXISTS idx_agent_turn_claims_quando
    ON public.agent_turn_claims (claimed_at);
