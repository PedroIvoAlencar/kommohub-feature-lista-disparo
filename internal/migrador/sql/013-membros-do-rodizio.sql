-- Quem entra no rodízio de leads.
--
-- Roda no schema de PRODUÇÃO (o do v1). Idempotente.
--
-- Até aqui a fila era todo admin e operador da conta — inclusive o dono da
-- agência, que é admin e não atende. NULL continua querendo dizer isso
-- (todos os que podem receber lead, e quem entrar depois também); uma lista
-- restringe o rodízio a essas pessoas. Só o rodízio: atribuir na mão e as
-- regras de automação seguem aceitando qualquer admin ou operador.
ALTER TABLE public.assignment_config
    ADD COLUMN IF NOT EXISTS membros_do_rodizio uuid[];
