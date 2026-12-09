-- Configuração por NÚMERO: a IA atende aqui? de onde vem o lead?
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Tabela à parte, e não colunas em whatsapp_instances, pelo mesmo motivo de
-- sempre: a v1 continua lendo aquela tabela no mesmo banco, e o banco não tem
-- backup. O que ela não conhece não pode quebrá-la.
--
-- Ausência de linha é o padrão e vale "IA atende, sem fonte declarada" — é o
-- comportamento de hoje, e quem não configurar nada não sente diferença.

CREATE TABLE IF NOT EXISTS public.whatsapp_instance_settings (
    instance_id uuid PRIMARY KEY
        REFERENCES public.whatsapp_instances(id) ON DELETE CASCADE,

    -- Desligar aqui faz a IA ignorar tudo que entra por este número, sem tirar
    -- o número do ar: o atendente continua recebendo e respondendo pelo painel.
    -- É o pedido de quem quer a IA só no comercial e humano no suporte.
    ai_enabled boolean DEFAULT true NOT NULL,

    -- De onde vem o lead que escreve neste número: "Instagram", "Google Ads",
    -- "Loja Centro". Texto livre porque a origem é do negócio do cliente, não
    -- uma lista que a gente consiga prever.
    source_label text DEFAULT ''::text NOT NULL,

    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
