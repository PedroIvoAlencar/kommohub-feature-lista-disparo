# Registro de decisões

Decisões estruturais e o que se perde com cada uma. Ordem cronológica; nenhuma foi revista até aqui.

---

## 1. Monólito modular com dois binários, não microserviços

**Contexto.** A v1 é um monólito. A v2 precisa escalar o processamento de IA independentemente do tráfego do painel: um pico de mensagens no WhatsApp não pode deixar o painel lento, e um relatório pesado não pode atrasar a resposta a um lead.

**Decisão.** Um módulo Go, dois binários (`api` e `worker`) na mesma imagem, compartilhando o domínio. Escalam separado no ECS; deployam juntos.

**O que se ganha.** Uma transação, um schema, um deploy, refatoração atravessando fronteiras sem coordenação entre repositórios. As fronteiras de domínio já estão desenhadas em `internal/domain`, então extrair um serviço depois é possível sem reescrever.

**O que se perde.** Não dá para escalar uma funcionalidade isolada, nem usar outra linguagem para uma parte. Uma falha de deploy derruba os dois. Aceito: o time é pequeno e o produto não tem uma parte que justifique isolamento próprio.

---

## 2. Contrato OpenAPI primeiro, código gerado versionado

**Contexto.** Na v1 o cliente de API é escrito à mão em TypeScript e os handlers à mão no backend. Nada garante que combinem, e a engenharia reversa mostrou o resultado: tipo de campo trafegando como rótulo em português, configuração de gatilho como JSON dentro de string, referências por nome onde deveriam ser ids.

**Decisão.** `api/openapi.yaml` é a fonte da verdade. O servidor Go sai de `oapi-codegen`, o cliente TypeScript de `orval`. **O código gerado é commitado.**

**O que se ganha.** O drift entre back e front deixa de ser possível. O diff do contrato aparece no PR, então uma mudança incompatível é visível na revisão em vez de aparecer em produção.

**O que se perde.** Uma etapa a mais no ciclo: mudar a API exige editar YAML e rodar `make gen`. Commitar o gerado polui o diff. Aceito — commitar evita que o build dependa de ferramenta instalada e torna o contrato revisável.

---

## 3. SPA em Vite, não Next.js com SSR

**Contexto.** A v1 usa Next.js 14 com App Router para um painel inteiramente autenticado.

**Decisão.** Vite + React como SPA estático, em S3 e CloudFront.

**O que se ganha.** Não há SEO a preservar atrás de um login. Sai um runtime Node de produção, sai um serviço ECS, saem os bugs de hidratação e a divisão servidor/cliente. O deploy do frontend vira upload em bucket.

**O que se perde.** Sem SSR, o primeiro carregamento mostra um esqueleto antes dos dados. Para um painel que o usuário deixa aberto o dia todo, é irrelevante.

---

## 4. Redis como infraestrutura operacional, não como cache

**Contexto.** O pipeline de IA precisa de fila com retry e agendamento, debounce por conversa, exclusão mútua por conversa, idempotência de webhook, rate limit compartilhado contra o Kommo, e fanout de eventos em tempo real entre várias tasks do ECS.

**Decisão.** Tudo isso no Redis: `asynq` para as filas, `redsync` para locks, `SETNX` para idempotência, um token bucket em Lua para rate limit, e pub/sub para o SSE.

**O que se ganha.** Um componente em vez de cinco (SQS, DynamoDB para locks, ElastiCache, EventBridge, API Gateway WebSocket). Custa menos, tem menos superfície e roda idêntico na máquina do dev.

**O que se perde.** O Redis vira ponto único de falha para o processamento assíncrono. Mitigado com réplica Multi-AZ e AOF — e, sobretudo, pela idempotência dos jobs: perder a fila atrasa o trabalho, não corrompe dado.

---

## 5. Debounce por época, não por cancelamento de job

**Contexto.** O agente espera alguns segundos antes de responder, para não reagir linha a linha quando o lead digita três mensagens seguidas.

**Decisão.** Cada mensagem incrementa um contador no Redis e agenda um job carregando o valor que viu. Ao acordar, o job compara com o contador atual: se mudou, chegou mensagem depois dele e o turno é de outro job. Ele sai sem fazer nada.

**O que se ganha.** Não depende de cancelar um job agendado — operação que, num sistema distribuído, corre contra o worker que já pegou a tarefa. A comparação acontece dentro do lock, então a decisão é sempre correta.

**O que se perde.** Jobs que acordam para não fazer nada. É barato: uma leitura no Redis.

---

## 6. Row-Level Security além do `WHERE`

**Contexto.** Um `WHERE account_id` esquecido vaza a conversa de um cliente para outro. Numa agência que atende concorrentes, isso encerra o contrato.

**Decisão.** RLS ligado em toda tabela com `account_id`. A aplicação abre a transação com `SET LOCAL app.current_account`; a policy compara. O role da aplicação não tem `BYPASSRLS`.

**O que se ganha.** O isolamento deixa de depender de disciplina de revisão.

**O que se perde.** Toda query de dado de cliente precisa passar por `postgres.InTenantTx`. Uma consulta legitimamente cross-tenant tem que ser explícita — o que é uma vantagem disfarçada de custo.

---

## 7. Provedor de WhatsApp atrás de uma porta

**Contexto.** O uazapi é uma biblioteca não oficial. Risco de banimento do número do cliente e de quebra sem aviso a cada mudança do WhatsApp. A v1 amarra o produto inteiro a ele.

**Decisão.** Uma interface `WhatsAppProvider` no domínio, com o uazapi como primeira implementação e a API oficial da Meta como segunda.

**O que se ganha.** O produto deixa de ser refém de um fornecedor não oficial, e a confiabilidade vira diferencial vendável em plano superior.

**O que se perde.** A interface precisa acomodar dois modelos bem diferentes — QR code e sessão de um lado, números verificados e templates aprovados do outro. Vai vazar abstração em algum ponto; melhor descobrir onde agora do que na migração forçada.

---

## 8. Replicar contra o schema de produção antes de melhorá-lo

**Contexto.** A fase 1 foi construída contra um schema novo — multi-tenancy com
`orgs`, Row-Level Security, `messages` particionada, rotação de refresh token,
recuperação de senha, rastreio de custo de IA. Ao conectar na AWS descobrimos
duas coisas: o v1 **já é Go**, com a mesma arquitetura de imagem única e vários
comandos (`api`, `ingest`, `scheduler`, `agent`, `web`); e o banco em produção
tem 29 tabelas com vocabulário próprio (`account_members`, `pipeline_stages`,
`ai_agents`, `followup_cadences`, `accounts.cor`, `accounts.ini`).

**Decisão.** A v2 passa a rodar contra o schema que já está em produção. O sqlc
lê `schema/producao/`, extraído do banco real. As migrations em `migrations/`
descrevem o schema **alvo** e ficam paradas até a fase de melhoria.

**O que se ganha.** O sistema replica sem migração de dados e sem janela de
parada. As funções que já são produtivas continuam produtivas enquanto o código
é reescrito por baixo. O risco de cutover cai quase a zero: os dois códigos
falam com o mesmo banco.

**O que se perde — e é preciso ser explícito.** Quatro entregas da fase 1
dependem de tabelas ou colunas que produção não tem, e ficam **adiadas**, não
concluídas:

| Funcionalidade | O que falta no banco |
|---|---|
| Rotação de refresh com detecção de reuso | tabela `refresh_tokens` |
| Recuperação de senha (lacuna 22) | tabela `password_resets` |
| Bloqueio por tentativas (lacuna 23) | `users.failed_logins`, `users.locked_until` |
| Segundo fator TOTP (lacuna 23) | `users.mfa_secret_enc`, `users.mfa_enabled` |

Também não existem em produção: `orgs` (as contas são raiz, e o JWT não pode
carregar `org_id`), Row-Level Security (o isolamento volta a depender de
disciplina no `WHERE`), e `ai_usage` — o que mantém a lacuna 08 aberta, já que
o alerta de orçamento continua sem nada por trás.

O código dessas funcionalidades **fica no repositório**, testado, esperando as
quatro migrations que a fase de melhoria vai aplicar. Não foi trabalho perdido;
foi trabalho antecipado.

---

## 9. Redis é opcional, e produção roda sem ele

**Contexto.** A arquitetura da v2 apoia sete funções no Redis (decisão 4). Ao
conectar na AWS, descobrimos que produção **não tem Redis**: a task do v1 traz
`STORE=postgres` e não há ElastiCache na conta. O v1 resolve tudo no Postgres,
com três workers próprios (`ingest`, `scheduler`, `agent`).

**Decisão.** `REDIS_ADDR` vazio desliga o Redis. A API sobe, autentica e serve
o painel; o que depende dele — filas com retry, debounce por época, locks,
rate limit contra o Kommo e o fanout do SSE — fica desligado, com aviso no log
e `readyz` respondendo `"redis": "desligado"`. O worker, que **é** a fila,
recusa subir sem Redis em vez de ficar de pé sem processar nada.

**O que se ganha.** Replicar o sistema não exige provisionar ElastiCache nem
esperar por ele. A v2 conecta no banco que já existe e serve o painel hoje.

**O que se perde.** Sem Redis não há tempo real (lacuna 16 continua aberta),
nem proteção contra o rate limit do Kommo, nem a garantia de que uma conversa
processa um turno de cada vez. São exatamente as melhorias da fase seguinte —
e o custo de ligá-las é uma instância `cache.t4g.small`.

---

## 10. Verificar contra produção de dentro da VPC, não expondo o banco

**Contexto.** O RDS não é público e o security group só aceita as tasks do
cluster. Testar a v2 contra os dados reais exigia alcançar a rede privada.

**Decisão.** A v2 roda como **task Fargate avulsa** no mesmo cluster e SG,
mais um security group temporário que libera a porta 8080 só para o IP do
desenvolvedor. `make prod-api` sobe, `make prod-api-parar` derruba.

**O que se ganha.** Nada em produção é alterado: nem os cinco serviços do v1,
nem o SG deles, nem o banco. A alternativa — tornar o RDS público e liberar um
IP — exporia a instância à internet para sempre depois de alguém esquecer a
regra.

**O que se perde.** O IP muda a cada task, então o `docker-compose.producao.yml`
é regerado a cada `make prod-api`. É o preço de não deixar rota permanente.

---

## 11. Não regravar o hash de senha enquanto o banco é compartilhado

**Contexto.** Produção guarda as senhas em **bcrypt** (`$2a$10$`); a v2 emite
argon2id. O `NeedsRehash` existe para atualizar o hash no login, que é a única
hora em que a senha em claro está disponível.

**Decisão.** A v2 passa a **verificar** bcrypt além de argon2id, mas o rehash
fica **desligado** no modo que fala com o schema de produção.

**O que se ganha.** Os usuários que já existem autenticam na v2 sem que nada
seja tocado.

**O que se perde.** As senhas seguem em bcrypt até o cutover. E é bom que
sigam: regravar uma delas como argon2id deixaria o **v1** — que só conhece
bcrypt — incapaz de autenticar aquele usuário. Enquanto os dois sistemas
dividem a tabela, o rehash tranca gente para fora. Há teste cobrindo isso.

---

## 12. Decifrar os segredos do v1 sem nunca exfiltrá-los

**Contexto.** Leads e contatos vêm do Kommo ao vivo, e falar com o CRM exige o
token de cada conta — cifrado no banco (`credentials.secret_ref`, em hex). Ler
isso exigia descobrir o esquema de cifra do v1, com uma armadilha: eu tinha
tratado a `SECRETS_KEY` como base64 (48 bytes) e rejeitado.

**Descoberta.** A `SECRETS_KEY` são 64 caracteres hexadecimais — 32 bytes, uma
chave AES-256. O v1 lê como hex; o esquema novo lê como base64. O enquadramento
do ciphertext é o padrão do Go: nonce de 12 bytes prefixado, AES-GCM.

**Como foi confirmado.** Um binário de diagnóstico descartável rodou como task
Fargate DENTRO da VPC, com a `SECRETS_KEY` real. Ele decifrou um segredo de cada
tipo e reportou APENAS o esquema — quantos bytes deu e os três primeiros
caracteres (`kommo_token` → 1083 bytes começando com `eyJ`, um JWT; `openai_key`
→ `sk-`; `uazapi_url` → `htt`). Nenhum segredo em claro foi impresso, logado ou
saiu da máquina. O diagnóstico existia para confirmar o algoritmo, não para ver
credencial. Confirmado, o binário foi removido; ficou o `crypto.AbridorV1`.

**A regra que isso fixa.** O token em claro existe só no processo da API, no
tempo de vida da chamada que o usa. Nunca é gravado, logado, nem devolvido ao
navegador. O `credencial.Servico` decifra sob demanda e descarta.

**O que se ganha.** Leads, contatos e — na sequência — Configurações e a
sincronização passam a ler o Kommo de verdade, com os tokens que já existem.

**O que se perde.** A v2 fica acoplada ao esquema de cifra do v1 enquanto
dividem o banco. Quando as credenciais migrarem para o envelope encryption novo
(KMS), o AbridorV1 vira código de migração e sai. Está isolado num arquivo só,
justamente para essa saída ser limpa.
---

## 13. Asaas como gateway, cobrando fatura avulsa em vez de assinatura

**Contexto.** O preço tem duas partes: assinatura de plataforma por conta conectada, valor fixo, e consumo de IA com markup sobre o custo real medido em `ai_usage`. A segunda parte só existe quando o mês fecha.

**Decisão.** Asaas como gateway. A fatura interna (`invoices`) é a fonte da verdade; o job de fechamento mensal emite **uma cobrança avulsa** (`POST /v3/payments`) com o total, `externalReference` apontando para a fatura e `billingType: UNDEFINED`. Não usamos o recurso de assinatura do Asaas.

**O que se ganha.** Pix, boleto e cartão na mesma cobrança, sem gateway internacional e sem cartão como única via — que no Brasil é churn. E o valor cobrado é sempre o valor real do mês: o Asaas gera a cobrança de uma assinatura **40 dias antes do vencimento**, ou seja, antes de o consumo do período existir. Assinatura de valor fixo emitiria sempre a fatura errada.

**O que se perde.** Não há débito recorrente automático de graça — para cobrar cartão sem intervenção é preciso guardar o `creditCardToken` e cobrar no fechamento. E a régua de inadimplência passa a ser nossa, não do gateway. Aceito: o fechamento já é um job idempotente nosso, e amarrar o estado da assinatura ao ciclo do Asaas seria dois relógios discordando.

**Consequência operacional.** A fila de webhooks do Asaas é sequencial e global: 15 falhas consecutivas pausam a entrega de **todos** os eventos, retidos por 14 dias. O handler é receptor fino — valida `asaas-access-token`, persiste o evento cru, responde `2xx` e processa na fila.

---

## 14. Integrações como serviços próprios; o núcleo segue monólito modular

**Contexto.** O cliente quer plugar outras plataformas no CRM — o Mercado Livre primeiro — e cada conta liga as que usar, quando quiser. Cada plataforma tem o seu jeito de autorizar, de avisar e de limitar: o Mercado Livre exige resposta às notificações em 500 ms, roda o refresh token a cada renovação e recusa texto fora do Latin-1 no pós-venda. Costurar isso dentro do núcleo, como foram o WhatsApp e o Instagram, espalharia cada plataforma por oito camadas e faria um tópico desligado no app de um cliente derrubar o deploy de todos.

**Decisão.** Cada integração roda num **binário e contêiner próprios** (`cmd/integracao-<slug>`), no mesmo repositório. A decisão 1 continua valendo para o núcleo; esta vale só para integrações.

- O **núcleo** segue dono de conversas, mensagens, leads, cards, IA, automações, notificações e tempo real. O painel só fala com ele.
- O **serviço** é dono do que é da plataforma: app do cliente, tokens, caixa de entrada das notificações, fila de saída e caches — num schema Postgres próprio (`integracao_<slug>`), com migrations, registro e cadeado próprios, aplicadas pelo próprio serviço na partida.
- Os dois conversam por **HTTP assinado** (HMAC sobre método, rota, timestamp e corpo): o serviço entrega eventos em `POST /webhooks/integracoes/{slug}`; o núcleo chama o serviço numa porta interna que nunca ganha domínio. O contrato é o pacote `internal/integracao/protocolo` — o único código que os dois dividem —, com fixtures que os testes dos dois lados leem.
- As **regras do canal** (resposta pública, resposta única, limite de caracteres, Latin-1, quem pode iniciar) vêm do manifesto do serviço. O núcleo não tem código específico de plataforma no caminho de envio.

**O que se ganha.** Uma plataforma nova é um serviço novo, sem mexer no envio, na IA nem nas automações. O serviço recebe e guarda mesmo com o núcleo fora do ar (deploy, queda) e entrega quando ele volta. Cada serviço tem o seu limite de CPU e memória e o seu pool de conexões.

**O que se perde.** Duas unidades de deploy em vez de uma; um segredo a mais por integração; o estado das contas conectadas existe em dois lugares (o espelho no núcleo, a verdade no serviço); e a FK do schema do serviço para `public.accounts` cruza schemas — é ela que apaga os tokens quando a conta some, e é o que impede, por ora, o serviço de ter um Postgres próprio. Mudar isso (recurso Coolify e banco separados) é o próximo passo quando o volume pedir, trocando a FK por um evento de "conta apagada".

---

## 15. O histórico de etapa é gravado por trigger, o primeiro do schema

**Contexto.** A Máquina de Vendas mede conversão por etapa e tempo até ganhar, e as duas medidas dependem de saber por onde cada lead passou. A etapa da conversa é gravada por oito caminhos: o webhook do Kommo, a IA, a automação, o CRM nativo, a importação, o primeiro contato, o card das integrações e a varredura. Um `INSERT` explícito em cada um deles seria esquecido no nono.

**Decisão.** A migration 029 cria `movimentos_de_etapa` e um trigger `AFTER INSERT OR UPDATE OF funnel, stage` em `conversations`. Quem moveu chega pela transação: o código chama `set_config('kommohub.origem_etapa', …, true)` (e `kommohub.usuario_etapa`, no movimento do painel) antes de gravar, pelo `gravarEtapa`. Sem esse aviso, a origem fica "entrada" na primeira etapa e "desconhecida" no resto: o movimento é registrado mesmo assim.

- O registro **nunca derruba a gravação da etapa**: o `INSERT` do histórico roda num bloco `EXCEPTION WHEN OTHERS` que vira `WARNING` no log do Postgres.
- O movimento guarda os **nomes** de funil e etapa (é o que a conversa guarda) e o **id** da etapa resolvido na hora, pelo par (funil, etapa), por causa dos status 142/143 globais do Kommo.
- Com Kommo, a IA e as automações movem o card lá e gravam o espelho daqui na hora (`espelharCardMovido`), com a autoria certa. O eco do webhook encontra a etapa igual e não registra de novo.
- O teste de paridade do migrador passou a comparar triggers e funções, não só tabelas e colunas.

**O que se ganha.** Nenhum caminho, presente ou futuro, move lead sem deixar rastro. A autoria é a única coisa que cada caminho precisa lembrar, e esquecê-la custa um rótulo, não um buraco no funil.

**O que se perde.** Comportamento escondido no banco: quem lê só o Go não vê o `INSERT`. O comentário de `historico_etapa.go` aponta para a migration, e o teste de paridade falha se o schema de produção divergir dela. O histórico começa no deploy da 029: o que aconteceu antes não se reconstrói.
