-- Lista de disparo: as lojas que o operador pretende contatar, antes de
-- enfileirar em envios_automaticos. Separada da fila porque a lista é sobre
-- a INTENÇÃO (marcação manual de verificado e disparado, e a observação de
-- cada loja) e a fila é sobre a EXECUÇÃO (status, lease, mensagem externa).
-- Uma linha aqui pode virar zero ou várias na fila (reenvio), e a fila pode
-- existir sem passar por aqui (cadência, automação) — são coisas diferentes.
--
-- Dois checkboxes independentes:
--   verificado — o operador conferiu telefone e @ antes de disparar
--   disparado  — a loja já entrou na fila (o botão "Disparar")
CREATE TABLE IF NOT EXISTS public.lista_de_disparo (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    account_id uuid NOT NULL,
    numero text NOT NULL,
    nome text DEFAULT ''::text NOT NULL,
    instagram text DEFAULT ''::text NOT NULL,
    verificado boolean DEFAULT false NOT NULL,
    verificado_em timestamp with time zone,
    disparado boolean DEFAULT false NOT NULL,
    disparado_em timestamp with time zone,
    observacao text DEFAULT ''::text NOT NULL,
    criado_por uuid,
    criado_em timestamp with time zone DEFAULT now() NOT NULL,
    atualizado_em timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT lista_de_disparo_pkey PRIMARY KEY (id),
    CONSTRAINT lista_de_disparo_account_id_fkey
        FOREIGN KEY (account_id) REFERENCES public.accounts(id) ON DELETE CASCADE,
    CONSTRAINT lista_de_disparo_criado_por_fkey
        FOREIGN KEY (criado_por) REFERENCES public.users(id) ON DELETE SET NULL,
    -- Um número por conta: a lista é CADASTRO, não log. Disparar de novo
    -- reusa a linha e só atualiza disparado_em.
    CONSTRAINT lista_de_disparo_numero_unico UNIQUE (account_id, numero)
);

-- Filtro da aba "Observação" (?aba=observacao) e da lista padrão
-- (os não disparados e não verificados primeiro).
CREATE INDEX IF NOT EXISTS idx_lista_de_disparo_conta
    ON public.lista_de_disparo (account_id, disparado, verificado, atualizado_em DESC);