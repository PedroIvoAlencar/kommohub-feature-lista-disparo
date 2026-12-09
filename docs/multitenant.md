# Como o multi-tenant está dividido

O tenant do KommoHub é a **conta** (`accounts`): um cliente da agência, com seu
Kommo, seus números de WhatsApp, sua chave de IA e suas conversas. Este
documento retrata como o isolamento entre contas está dividido **hoje**, camada
por camada — incluindo o que ainda é promessa e o que é furo conhecido.

A frase que resume o estado atual:

> **O isolamento hoje é disciplinar, não estrutural.** Toda cerca efetiva é
> código Go — `autorizarConta` no portão, `WHERE account_id` em cada query,
> `InTenantTx` nas escritas. O RLS que tornaria o isolamento estrutural existe
> completo em `migrations/00011_rls.sql`, mas o banco de produção não o tem.

---

## 1. O regime duplo: schema real × schema alvo

Tudo neste documento deriva de uma decisão registrada em `sqlc.yaml:3-8`: a v2
roda contra **as tabelas que já existem em produção** (`schema/producao/001_schema_v1.sql`,
37 tabelas, zero policies, zero roles), enquanto `migrations/` descreve o schema
**alvo** (RLS, particionamento, roles) e fica parado até a fase de melhoria.

| | Produção (v1, real) | Alvo (v2, `migrations/`) |
|---|---|---|
| Fonte do sqlc | `schema/producao` → pacote `dbv1` | `queries/` → pacote `db` (órfão, congelado) |
| RLS | **nenhum** | policy `tenant_isolation` em toda tabela com `account_id` (`00011_rls.sql:146-179`) |
| Roles | conexão única da aplicação | `kommohub_app` e `kommohub_migrator`, ambos `NOBYPASSRLS` (`00011_rls.sql:78-127`) |
| Vínculo usuário↔conta | `account_members` | `memberships` (nome diferente!) |
| Isolamento efetivo | `WHERE account_id` escrito à mão | `account_id = app_current_account()` no banco |

A consequência mais importante: **`InTenantTx` seta uma GUC que nenhuma policy
lê em produção.** O `set_config('app.current_account', ...)` de
`internal/adapter/postgres/pool.go:59` é hoje um no-op de segurança — está
preparado para o dia em que as policies existirem. E ligar o RLS não será só
rodar a migration: as ~257 leituras via `s.q()` acontecem fora de transação,
então com policies ativas todas voltariam **zero linhas** (GUC ausente = NULL =
falha fechada). O caminho de leitura inteiro precisaria migrar junto.

---

## 2. Quem é o tenant

```
orgs ──< accounts ──< account_members >── users
             │
             └── modo derivado: subdomain == "" → SOLO (sem Kommo)
```

- **`orgs`** existe no schema, mas em produção é quase decorativa: a claim
  `org` do JWT só participa de `CreateAccount`, e o repositório de produção
  descarta o `orgID` recebido (`reposv1.go:246-249`). A cerca efetiva entre
  clientes é **exclusivamente `account_members`**.
- **Modo da conta** não é coluna: `paraConta` deriva `ModoSolo` de
  `subdomain == ""` (`internal/adapter/postgres/reposv1.go:156-159`), e
  `credencial.Servico.Kommo` devolve `ErrNaoConfigurada` para subdomínio vazio —
  todo caminho que precisa do CRM falha limpo em conta solo.
- **Papéis**: `admin | operator | viewer`, na coluna `role` de
  `account_members`, nunca no token (`internal/platform/auth/jwt.go:19-31`).
- **Super admin**: flag `users.is_super_admin` vira a claim `sa`. O bypass
  existe em **um único lugar**: gestão de acessos (`membros.go:25-40`). Nas
  demais rotas, super admin sem vínculo leva 404 como qualquer um.

---

## 3. A requisição: identidade no token, autorização por request

O JWT (HS256, 15 min) carrega só **quem é** — `uid`, `org`, `email`, `sa`. Nem
lista de contas nem papel viajam no token; o que a pessoa pode fazer em qual
conta é resolvido a cada requisição (`jwt.go:35-45`).

O caminho de toda rota `/accounts/{id}/...`:

1. **`Autenticar`** (`middleware.go:94-128`): Bearer obrigatório fora de
   `rotasPublicas` (`/auth/*`, `/webhooks/` por prefixo, `/healthz`, `/readyz`).
2. **`autorizarConta`** (`handlers/servidor.go:151-161`): desce até
   `SELECT role FROM account_members WHERE user_id = $1 AND account_id = $2`
   (`queries-v1/contas.sql:24-26`). **Existir a linha, com qualquer papel,
   autoriza.**
3. **Negativa é 404, nunca 403** (`conta.go:195-198`): responder 403 numa conta
   de outro cliente confirmaria que ela existe.

O SSE repete a mesma regra: o bilhete (`POST /events/ticket`) passa por
`autorizarConta` e grava cookie com o próprio access token; o `GET /events`
reconfere `AutorizarLeitura` antes de inscrever (`sse_rota.go:50-89`).

**Onde o papel é de fato aplicado**: criar conta (`PodeCriarConta`), apagar
conta (`AutorizarAdmin` + nome digitado) e gestão de membros. **E só.** Ver §8.

---

## 4. A camada de dados: três variantes de transação e um atalho

| Primitiva | O que faz | Uso |
|---|---|---|
| `InTenantTx` (`pool.go:52-71`) | tx + `set_config('app.current_account', ..., true)` | **52 chamadas em 15 handlers** — todas as escritas (`*_escrita.go`, ações) |
| `InUserTx` (`pool.go:107-126`) | tx + `app.current_user_id` | 1 chamador: "quais contas este usuário enxerga", antes de existir conta corrente |
| `InTx` (`pool.go:76-91`) | tx crua, sem escopo | **3 chamadores**, todos criação atômica cross-tenant: conta+vínculo, org+usuário+conta |
| `s.q()` (`servidor.go:146`) | `dbv1.New(pool)` direto, sem tx, sem GUC | **~257 usos em 45 handlers** — todas as leituras |

O contrato do atalho `s.q()` está no próprio comentário: *a autorização já foi
feita por `autorizarConta`*; o escopo de dados fica todo no `WHERE account_id`
das queries. Das **242 queries** do `queries-v1`, **208 carregam `account_id`**;
as 34 sem são plano de controle (`usuarios.sql`, criação de conta), jobs de
plataforma deliberados ou tabelas v1 sem a coluna.

Tabelas de produção fora do padrão `account_id`:

- **Globais (4)**: `orgs`, `accounts`, `users`, `goose_db_version` — precisam
  ser lidas antes de existir contexto de conta.
- **Filhas por FK indireta (4)**: `followup_steps` (via cadence),
  `whatsapp_instance_settings` (via instance), `agent_turn_claims` e
  `conversation_instances` (via conversation). O escopo depende da disciplina
  do chamador — a query filtra pela FK e a amarra com a conta é conferida em
  outra query, antes.
- **`account_id` NULLABLE (4)**: `audit_log`, `blueprints`, `notifications`,
  `webhook_events`.

---

## 5. Segredos por conta

Cada conta guarda até **7 credenciais** na tabela `credentials` — `kommo_token`,
`openai_key`, `uazapi_url`, `uazapi_token`, `uazapi_instance`,
`mcp_produtos_url`, `mcp_produtos_token` — com `UNIQUE (account_id, kind)`
(`schema:175-183`; a lista do domínio em `credencial/servico.go:19-30` é
idêntica ao CHECK do banco). A URL do MCP também é cifrada: endereço de MCP
hospedado às vezes carrega a chave no próprio caminho.

**Dois esquemas de cifra convivem**, pela mesma razão do regime duplo:

- **v1 (produção)**: AES-256-GCM com `SECRETS_KEY_V1` (hex), sem AAD —
  `AbridorV1` (`crypto/segredosv1.go`) escreve o formato que o v1 já lia.
- **v2 (alvo)**: envelope — DEK aleatória por segredo, `MASTER_KEY` sela a DEK,
  AAD amarra o ciphertext ao dono (`"kommo:"+subdominio`) — usado pelo domínio
  `conta` contra o schema alvo (`crypto/envelope.go`).

Regras que valem nos dois:

- **Segredo nunca volta ao navegador.** Só `crypto.Hint()` (`····` + 4 últimos
  caracteres), montado a partir do valor que o painel **acabou de enviar** — o
  gravado nunca é relido para isso. Leituras devolvem booleanos de presença; da
  URL do MCP volta só esquema+host (`plataforma.go:144-146`).
- **Chave da OpenAI: conta primeiro, agência depois** (`agente_chave.go:32-54`).
  O fallback para `OPENAI_API_KEY` (chave da plataforma) só acontece em
  `ErrNaoConfigurada` — falha de **decifra** não cai no fallback, senão a
  cobrança iria para a agência mascarando um problema de cifra. A origem
  (`daPlataforma`) é sempre dita, porque consumo na chave da agência é o que
  ela cobra de volta.
- **`OPENAI_BASE_URL` é por processo, não por conta**: a mesma base vale para o
  adapter (`NovoLLM`) e para o caminho chat direto (`Deps.OpenAIBaseURL` →
  `chamarChatOpenAI`), porque um gateway configurado tem que valer para o
  processo inteiro (`servidor.go:107-113`).
- **Exceção estrutural**: o token de cada número **adicional** de WhatsApp mora
  em `whatsapp_instances.token_ref` — o `UNIQUE (account_id, kind)` de
  `credentials` só comporta um por tipo. A cifra é deliberadamente a mesma
  (`AbrirRef`/`SelarRef`): "uma segunda chave seria uma segunda coisa para
  perder".

---

## 6. A fronteira com provedores: a conta vem da URL

Os webhooks de entrada resolvem o tenant **pelo path**:
`/webhooks/whatsapp/{account_id}` e `/webhooks/kommo/{account_id}`, rotas
públicas (`security: []`).

- **Autenticação real é URL-capacidade**: o UUID da conta precisa existir
  (`webhooks.go:142-147`). Nem Kommo nem uazapi assinam webhooks; o HMAC com
  `WEBHOOK_SECRET` (`X-KommoHub-Signature` + janela de 5 min) é conferido
  **somente quando os headers vêm** (`webhook.go:31-55`).
- **Dedupe na entrada**: `webhook_events` com `UNIQUE (source, external_id)` e
  `ON CONFLICT DO NOTHING`, dentro de `InTenantTx` — reentrega não reprocessa.
  Atenção: o UNIQUE **não inclui `account_id`** (ver §8).
- **Qual número recebeu**: o uazapi manda o token da instância no envelope; o
  casamento é por **comparação de tokens decifrados** um a um
  (`numeros.go:36-84`) — não dá para casar em SQL porque AES-GCM com nonce
  aleatório produz bytes diferentes a cada gravação. O vínculo fica em
  `conversation_instances`, e **a resposta sai sempre pelo número por onde o
  lead entrou** (`credenciaisDaConversa`, `numeros.go:85-118`).
- **Cliente Kommo por conta**: `clienteKommo(contaID)` decifra
  subdomínio+token e monta `https://<subdominio>.kommo.com/api/v4`, com rate
  limit **por conta** (`"kommo:"+contaID`, ~7 req/s do lado do Kommo;
  `kommo/client.go:105-122`). Sem Redis (produção), o limitador degrada para um
  `rate.Limiter` local com a mesma taxa.
- **Terceiro webhook** (`/webhooks/automation/{token}`): o token **é** o UUID da
  regra, tratado como credencial; a conta dona sai da própria linha da regra,
  com lookup cross-tenant deliberado e 404 uniforme para token ilegível ou
  inexistente.

No **modo solo**, a conversa nasce com `external_lead_id` nulo ("estado de
primeira classe"), cai na primeira etapa do CRM nativo local, `mover_card` vira
movimento local, e ações que exigem Kommo respondem
`"Kommo não configurado nesta conta"` em vez de quebrar.

---

## 7. Processos de fundo: uma porta cross-tenant, laços por conta

A descoberta de contas é **uma única query cross-tenant**:
`ListarTodasAsContasV1` (`SELECT ... FROM accounts`, sem WHERE — comentário:
"todas quer dizer todas mesmo"). Quem a usa: o tick de automações, o tick de
cadência, o digest e a varredura. O padrão é sempre o mesmo:

```
ListarTodasAsContasV1 → for conta { RodarX(ctx, conta.ID, ...) } — erro vira WARN e continua
```

O isolamento dentro do laço é o parâmetro `contaID` aplicado no `WHERE` de cada
query (`tick.sql`: todas as consultas do tick filtram por `@account_id`).

| Binário | Papel | Proteções |
|---|---|---|
| `cmd/tick` | relógio de produção (EventBridge→Fargate, 5 min, **sem Redis**) | `pg_try_advisory_lock` **global da plataforma** antes de qualquer trabalho — rodada concorrente sai sem duplicar |
| `cmd/worker` | consumidor asynq — **não roda em produção**; nenhum produtor enfileira hoje | payload de todo job carrega `AccountID`; idempotência por `TaskID("turno:<conv>:<epoca>")` |
| `cmd/varredura` | reconciliação manual | `-conta <uuid>` ou todas; dry-run por padrão, `--gravar` liga a escrita |

Idempotência é a regra da casa (CLAUDE.md): a cadência avança `next_run_at` a
cada envio (reexecutar não reenvia), o razão `automation_dispatches` trava
re-disparo por (conta, regra, conversa), e o turno do agente é reivindicado em
`agent_turn_claims` **antes** de chamar o modelo.

**SSE por conta**: o hub separa assinantes num mapa por `accountID` e o fanout
Redis usa um canal por conta (`"events:"+accountID`); a inscrição só acontece
depois de `AutorizarConta`. Os processos de fundo **não têm hub** —
`publicarEvento` é nil-safe de propósito, e o painel vê o efeito na próxima
revalidação.

**Mídia (S3)**: um bucket por instalação, com `produtos/<conta>/` e
`audios/<conta>/` como fronteira; `URLTemporaria` e `Apagar` passam por
`conferirDono`, que recusa chave fora dos prefixos da conta — segunda tranca
além do filtro do banco.

**Painel**: a conta ativa vive em `localStorage` (`kh_current_account`, só o
ID), é validada contra a lista de vínculos do servidor a cada carga, e o
backend sempre reconfere via `autorizarConta` — o localStorage escolhe, nunca
autoriza.

---

## 8. Furos conhecidos

Retrato honesto do que **não** está cercado hoje. Nenhum item abaixo é novo
nesta análise sem verificação — cada um tem endereço.

| # | Furo | Onde |
|---|---|---|
| 1 | **Papel não é aplicado nas escritas**: fora de criar/apagar conta e `/members`, um `viewer` executa qualquer escrita (criar automação, editar agente, apagar funil, assumir conversa). `AutorizarEscrita` existe no domínio e tem **zero chamadores**. | `conta/servico.go:172-183` |
| 2 | **RLS inerte em produção**: a GUC de `InTenantTx` não é lida por policy nenhuma; a "segunda barreira" só existe no schema alvo. Ligar exige migrar o caminho de leitura (`s.q()`) junto. | `pool.go:59`, `migrations/00011_rls.sql` |
| 3 | **Webhooks de provedor sem assinatura**: sem os headers, o HMAC não é conferido; a barreira é o UUID da conta existir — e esse UUID não é um segredo dedicado (aparece em toda resposta da API para membros da conta). Quem o souber injeta mensagens e eventos de lead. | `webhook.go:31-55` |
| 4 | **Dedupe de webhook é cross-tenant**: `UNIQUE (source, external_id)` sem `account_id` — evento de outra conta com o mesmo id externo é engolido como duplicata, em silêncio. | `schema:693-696` |
| 5 | **Replicação entre contas escreve com autorização de leitura**: um `viewer` com vínculo em duas contas replica automações/funis/campos de uma para a outra — a versão em massa do furo 1. | `replicacao.go:80` |
| 6 | **Retenção configurável e não executada**: o painel grava `retention_days` por conta, mas o job `lgpd:expurgar` é stub da fase 6 num worker que não roda em produção. O dado fica para sempre. | `plataforma_escrita.go:33`, `cmd/worker/main.go:227` |
| 7 | **Orçamento e billing por conta são código morto/documento**: `Guardas.Bloqueio` (orçamento) sem chamador; `GetUsage` devolve zeros fixos; Asaas/invoices existem só em `docs/decisoes.md` — cobrar consumo hoje é minerar CloudWatch. | `agent/llm.go:142-161`, `decisoes.md:225-235` |
| 8 | **Log sem conta**: o pacote de telemetria promete `account_id` em toda linha, mas `WithAccountID` tem zero chamadores — o "uso de IA" das tarefas (resumo, ficha, digest) sai sem conta, minando a contabilidade mínima da lacuna 8. | `platform/telemetry/log.go:86-88` |
| 9 | **Rate limit só na saída para o Kommo**: `OpenAIPorConta` e `WhatsAppPorNumia` estão declaradas e nunca usadas; não há throttle de entrada na API (nem no login — a única contenção é o custo do argon2id). | `redis/bucket.go:84-86` |
| 10 | **Logout não revoga**: refresh sem estado em produção (sem tabela `refresh_tokens`); o par access+refresh vale até expirar. Limitação documentada da decisão 8. | `jwt.go:110-141` |
| 11 | **Trilha de auditoria órfã**: `audit_log` e `agent_actions` existem em produção com índice por conta, e o v2 não as escreve nem lê — ações administrativas e tool calls do agente não deixam registro consultável. | `schema:102`, `schema:52` |
| 12 | **Worker sem o lock que o comentário promete**: `cmd/worker/main.go:155` afirma um lock que não existe no scheduler; N instâncias = N enfileiramentos por minuto. Mitigado porque produção não roda o worker. | `cmd/worker/main.go:155-169` |

---

## 9. Regras de bolso para código novo

1. **Dado de cliente → a query leva `account_id` e a escrita vai em
   `InTenantTx`.** A regra do CLAUDE.md continua sendo a única cerca real
   enquanto o RLS não sobe — uma query nova que esqueça o parâmetro vira
   cross-tenant **em silêncio**, sem rede de segurança.
2. **`InTx` só com justificativa de plataforma** — hoje são 3 chamadores, todos
   criação atômica. Se o quarto não for óbvio, provavelmente está errado.
3. **Cross-tenant deliberado passa por `ListarTodasAsContasV1` + laço por
   conta** com erro-vira-WARN — não por uma query nova sem WHERE.
4. **Segredo novo**: cifra do esquema v1 (`SECRETS_KEY_V1`), nunca em claro,
   nunca de volta ao navegador — só `Hint`. Se não couber no
   `UNIQUE (account_id, kind)`, o precedente é `token_ref` na tabela própria,
   com a **mesma** chave.
5. **Config de processo ≠ config de conta**: base de gateway (`OPENAI_BASE_URL`,
   `KOMMO_BASE_URL`) é do processo; chave e credencial são da conta.
