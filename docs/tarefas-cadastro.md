# Cadastro self-service — tarefas executáveis

Objetivo: o cliente entra em `zielhub.com`, cria a conta sozinho, conecta o Kommo
e o WhatsApp e vê o agente atender — sem ninguém do nosso lado no meio.

Cada tarefa abaixo tem **o que fazer**, **onde**, **critério de aceite** e
**esforço**. A ordem importa: as três primeiras são pré-requisito de segurança, e
nenhuma tela de cadastro pode subir antes delas.

## O achado que encurta o caminho

O código **já fala em organização**. O JWT carrega `OrgID`
([jwt.go:42](../internal/platform/auth/jwt.go)), o domínio de acesso tem
`Usuario.OrgID`, o de contas tem `OrgID` em vários pontos. O que falta é o dado:
o repositório da v1 devolve **`OrgID: uuid.Nil`**
([reposv1.go:66](../internal/adapter/postgres/reposv1.go)), porque a tabela
`orgs` não existe no schema de produção e `users` não tem a coluna.

Ou seja: não é preciso inventar multi-tenancy. É preciso **ligar** o que já está
desenhado. Isso muda o tamanho da tarefa 1 de "reescrever o modelo" para
"preencher um campo que todo mundo já lê".

---

## Bloco A — separar os clientes pagantes

Sem isto, cada cliente que se cadastra enxerga os clientes de todos os outros.

### A1. Tabelas e colunas de organização
**O quê:** `orgs (id, name, plan, created_at)`, `users.org_id`, `accounts.org_id`.
**Onde:** DDL aditivo em `cmd/varredura/main.go` (o mesmo caminho de `products`) e
migration equivalente em `migrations/`. Schema do sqlc em
`schema/producao/001_schema_v1.sql`.
**Backfill:** uma org por instalação existente; todos os usuários e contas atuais
apontam para ela. Ninguém percebe a mudança.
**Aceite:** `varredura -ddl` mostra as três como aplicadas, e nenhuma linha fica
com `org_id` nulo.
**Esforço:** meio dia.

### A2. O `OrgID` deixa de ser nulo
**O quê:** `paraUsuarioV1` passa a ler a coluna; `BuscarUsuarioPorEmailV1` e a
criação de usuário passam a incluí-la.
**Onde:** `internal/adapter/postgres/reposv1.go`, `queries-v1/usuarios.sql`.
**Aceite:** um login devolve JWT com `org` preenchido. Teste que falha se voltar a
`uuid.Nil`.
**Esforço:** 2 horas.

### A3. Escopo por organização em toda leitura
**O quê:** listagem de contas, permissões, membros e o guarda de acesso passam a
filtrar por `org_id`. O caso mais grave está em
[membros.go:30](../internal/transport/http/handlers/membros.go): hoje, para super
admin, o servidor confere só que a conta **existe**.
**Aceite (é a tarefa inteira):** um teste que loga como super admin da org A e
recebe **zero linhas** de tudo que é da org B — contas, conversas, automações,
produtos, mídia. Sem esse teste verde, nada do bloco B sobe.
**Esforço:** 2 dias.

### A4. RLS por organização
**O quê:** ligar Row-Level Security nas tabelas com `org_id`, no espírito do que
[migrations/00011_rls.sql](../migrations/00011_rls.sql) já projetou por conta.
**Por quê:** com RLS, um `WHERE` esquecido devolve zero linhas em vez do dado do
concorrente. Só nesta base, hoje, encontramos três lugares onde uma condição
faltando passou meses sem ninguém ver.
**Aceite:** o teste de A3 continua verde com o filtro do Go **removido de
propósito** numa query — o banco segura sozinho.
**Esforço:** 1 dia.

---

## Bloco B — o cadastro

### B1. Contrato do cadastro
**O quê:** `POST /signup` público — nome, e-mail, senha, nome da empresa. Devolve
o mesmo par de tokens do login. Mais `POST /signup/verificar` e
`POST /signup/reenviar`.
**Onde:** `api/openapi.yaml`, com `security: []` explícito como as outras rotas
públicas. Depois `make gen`.
**Aceite:** contrato gerando cliente e servidor; `make validate` sem erro novo.
**Esforço:** 2 horas.

### B2. Criação de organização e primeiro usuário
**O quê:** numa transação: cria `org`, cria `user` como admin da própria org,
cria a assinatura em `trialing`. Senha em argon2id, como o resto do sistema.
**Onde:** `internal/domain/acesso` (a regra) e um handler novo.
**Cuidados que já mordem em produção:** e-mail é único global (`citext`); um
cadastro repetido devolve mensagem que **não revela** se o e-mail existe.
**Aceite:** dois cadastros com o mesmo e-mail — o segundo não cria nada e não
vaza a existência do primeiro. E o usuário criado enxerga zero contas de outras
orgs (o teste de A3, agora pelo caminho do cadastro).
**Esforço:** meio dia.

### B3. Verificação de e-mail
**O quê:** tabela `email_verifications (user_id, token_hash, expira_em, usado_em)`,
envio do link e bloqueio das ações que criam custo até verificar — conectar Kommo
e conectar número. Ler o painel, não.
**Por quê:** sem isso, o primeiro robô que achar a rota cria mil organizações.
**Aceite:** conta não verificada recebe 403 com texto que diz o que fazer ao
tentar conectar um número; o link expira e o reenvio funciona.
**Esforço:** meio dia. **Depende de** ter serviço de e-mail — hoje **não há
nenhum** no projeto. Ver dependências.

### B4. Freio contra abuso
**O quê:** rate limit por IP e por e-mail no cadastro e no reenvio, reusando
`internal/platform/ratelimit`. Recusar domínio descartável.
**Atenção:** o rate limit atual mora no Redis, e **a pilha econômica não tem
Redis** — o log diz "sem Redis: rate limit desligado". Precisa de um caminho por
banco, ou o freio não existe justamente onde o cadastro é público.
**Aceite:** 20 cadastros seguidos do mesmo IP são recusados, com Redis desligado.
**Esforço:** meio dia.

### B5. Tela de cadastro
**O quê:** `/cadastro` no painel — nome, empresa, e-mail, senha, com `<form>` de
verdade e `autocomplete` (a v1 falhava nisso, lacuna 21). Depois, tela de
"confirme seu e-mail".
**Onde:** `web/src/routes/`, no mesmo desenho do login.
**Aceite:** gerenciador de senha preenche; erro do servidor aparece com a frase
do servidor, não uma genérica.
**Esforço:** meio dia.

---

## Bloco C — chegar até a primeira conversa

Cadastro sem isto vira conta morta: a pessoa entra, não sabe o que fazer e some.

### C1. Onboarding guiado
**O quê:** três passos com estado visível — conectar Kommo, conectar número,
escrever o prompt. Cada um com o que já existe no produto (wizard, QR, editor).
**Aceite:** um usuário novo, sem instrução nenhuma, chega ao QR code em menos de
três minutos.
**Esforço:** 1 dia.

### C2. Conta de demonstração
**O quê:** ao criar a org, uma conta em **modo solo** já configurada, com prompt
de exemplo e um produto no catálogo — para a pessoa ver o agente responder antes
de ter Kommo.
**Por quê:** hoje o caminho até a primeira resposta passa por token do Kommo,
número de WhatsApp e chave da OpenAI. É muita coisa antes do primeiro "uau".
**Aceite:** dá para conversar com o agente no playground sem ter conectado nada.
**Esforço:** meio dia.

### C3. Aviso quando a IA não responde
**O quê:** ligar as falhas de crédito e chave inválida da OpenAI ao evento
`budget_exceeded`, que já existe na matriz de notificações.
**Por quê:** foi exatamente o que aconteceu na zielhub — tudo configurado, a IA
muda, e a causa só apareceu no CloudWatch. Num cliente self-service, isso vira
cancelamento silencioso.
**Aceite:** com a chave sem crédito, o painel mostra o aviso; o log deixa de ser o
único lugar onde a informação existe.
**Esforço:** 2 horas.

---

## Bloco D — fechar o funil

### D1. Trial com fim
**O quê:** `trial_ends_at` na assinatura, aviso no painel faltando 3 dias e
bloqueio de escrita ao vencer — nunca apagar dado nem desconectar número em
silêncio.
**Aceite:** trial vencido bloqueia conectar número e continua deixando ler.
**Esforço:** meio dia.

### D2. Cobrança
**O quê:** o que está no [plano de cobrança](plano-cobranca.md) — medidor de
instâncias, registro de replicação, fechamento e Asaas.
**Esforço:** ver aquele documento.

### D3. Trocar o CTA da LP
**O quê:** em `marketing/index.html`, o botão "Pedir acesso" vira "Criar conta"
apontando para `/cadastro`. É uma linha, e é a última — antes disso o botão
levaria a uma tela que não termina em nada.
**Esforço:** 5 minutos.

---

## Dependências que não são código

| # | O quê | Por que trava |
|---|---|---|
| 1 | **Serviço de e-mail** (SES ou equivalente) | Não existe nenhum no projeto. Sem ele não há verificação, nem recuperação de senha, nem aviso de trial. B3 depende disto |
| 2 | **Rate limit sem Redis** | A pilha econômica não tem Redis, e o rate limit atual depende dele. Cadastro público sem freio é convite a robô |
| 3 | **Decisão do trial** | Quantos dias, e o que trava ao acabar |
| 4 | **Domínio do painel** | Hoje é `kommohub.zielhub.com` para um produto que se chama ZielHub |

## Ordem sugerida

A1 → A2 → A3 → A4 → B1 → B2 → B4 → B5 → C2 → C1 → B3 → C3 → D1 → D3

B3 aparece tarde de propósito: depende do e-mail, que é dependência externa. Dá
para lançar em beta fechado sem verificação — com convite, sem rota pública — e
ligar B3 antes de abrir para o mundo.

Somando: **cerca de 8 a 9 dias** de trabalho, dos quais 3 a 4 são o bloco A. O
bloco A é o que não dá para apressar: é ele que separa um cliente pagante do
outro.
