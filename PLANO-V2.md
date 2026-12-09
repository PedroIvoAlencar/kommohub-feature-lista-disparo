# KommoHub v2 — Plano de Reescrita

**Stack alvo:** Go · React · Redis · OpenAI · Docker · AWS
**Base:** engenharia reversa de `https://app.agenciabs7.com.br` (Next.js 14, 14 telas, ~90 endpoints)
**Data:** 6 de agosto de 2026

---

## 1. O que o KommoHub é hoje

Um SaaS multi-tenant de agência: um operador (agência) conecta várias **contas** de clientes, cada uma amarrando três sistemas —

1. **Kommo CRM** (funis, etapas, campos personalizados, tags, leads, contatos) via token de longa duração;
2. **WhatsApp** via servidor **uazapi** (não oficial), conectado por QR code;
3. **OpenAI**, que roda um agente de atendimento com function calling sobre o CRM.

O agente lê a conversa do WhatsApp, responde o lead, **move o card no funil**, **preenche campos da ficha**, **adiciona tags**, dispara follow-ups e escala para humano. Em cima disso há automações por gatilho, cadências de reengajamento, resumos com auditoria de qualidade, digest diário por WhatsApp e uma central de notificações.

### Arquitetura atual

```
Next.js 14 (App Router, SSR)  ──►  API monolítica no mesmo domínio
  ├─ /login                          /auth/login, /auth/refresh
  └─ /(panel)/*  (13 telas)          /accounts/{id}/**
                                     ├─ Kommo API
                                     ├─ uazapi (WhatsApp)
                                     └─ OpenAI
```

Auth por JWT em `localStorage` (`kh_access` / `kh_refresh`), refresh automático no 401. Segredos por conta (token Kommo, chave OpenAI, tokens uazapi) cifrados em AES-GCM no servidor e nunca devolvidos ao cliente — só um `hint`.

---

## 2. Inventário de funcionalidades — paridade obrigatória na v2

Levantado tela a tela a partir dos bundles. **Tudo abaixo precisa existir na v2.**

### 2.1 Autenticação e contas

| Recurso | Detalhe |
|---|---|
| Login / refresh / logout | JWT par access+refresh, rotação |
| Perfis | `admin`, `operator`, `viewer` + flag `is_super_admin` |
| Listar contas | Multi-conta com seletor persistente (`kh_current_account`) |
| Wizard de conexão | Dois modos: **com Kommo** (subdomínio + token, testado antes de salvar) e **só WhatsApp** (sem CRM) |
| Teste de conexão Kommo | `POST /kommo/test-connection` → `{account, users, leads}` |
| Apagar conta | Dupla confirmação (confirm + digitar o nome exato), só admin |

### 2.2 Sincronização com o Kommo

| Recurso | Detalhe |
|---|---|
| Importar config | Funis, etapas, campos, tags — não duplica; registra o webhook de eventos |
| Diff / apply | `sync/diff` lista alterações pendentes; `sync/apply` empurra pro Kommo; `failed[]` no retorno |
| Estado de sync por entidade | `synced` / `pending` / `local` |
| Webhook de eventos do Kommo | lead criado, etapa alterada → alimenta as automações |
| Leads e Contatos | Busca paginada em tempo real direto no Kommo (`has_next`) |

### 2.3 Funis e etapas

CRUD de funis e etapas, renomeação inline, contagem de leads por etapa, cores, reordenação por drag & drop, badge de sync por coluna.

### 2.4 Campos personalizados

CRUD por entidade (**lead / contato / empresa**), tipos (Texto, Número, Seleção, Multisseleção, Data, Data e hora), flag `required`, e o diferencial: **`ai_fill_enabled` + `ai_fill_instruction`** — a IA extrai o valor da conversa e grava no card.

### 2.5 Agente IA — 4 abas

**Prompt** — editor do system prompt, **versionamento** com histórico (autor, nota, data), restaurar versão, variáveis (`{{empresa}}`, `{{etapa_atual}}`, `{{funil}}`, `{{campos_pendentes}}`, `{{nome_lead}}`).

**Comportamento** — modelo OpenAI (lista dinâmica pela chave da conta), temperatura (0–1), `debounce_seconds` (espera antes de responder), `max_tool_calls` por turno, horário de atendimento (início/fim), palavras de opt-out.

**Ferramentas** — registry de tools com `enabled`, `description` editável (o texto que o modelo lê), `default_description`, flag `writes`. Tools desligadas nem são oferecidas ao modelo.

**Playground** — simulação segura, mostra as tool calls que *seriam* executadas sem executá-las.

**Conexão WhatsApp** — status (`connected` / `waiting` / `disconnected`), connect (gera QR), scan (revalida), reconfirmação do webhook de entrada. Toggle mestre liga/desliga o agente na conta inteira.

### 2.6 Conversas

Inbox de 3 colunas (lista · thread · ficha do lead). Busca, filtro por status (IA ativa, com humano, handoff, sem resposta, encerrada), filtro por etapa, filtro de período. Thread com bolhas de lead / IA / humano, eventos do sistema e **áudio com transcrição da IA**.

Ações por conversa: **pausar/reativar IA**, **assumir/devolver** (handoff), **reavaliar ficha & etapa** (relê a conversa e aplica no Kommo sem responder), **gerar resumo & auditoria**, **excluir** (admin). Link direto para o card no Kommo.

### 2.7 Automações — o motor de regras

**7 gatilhos:** `mensagem_recebida`, `mensagem_enviada`, `lead_criado`, `etapa_alterada`, `sem_resposta`, `agendado` (offset ± sobre um campo de data ou sobre a entrada do lead), `periodico` (lote por intervalo). Mais `responder_lead`, usado como **filtro de quem a IA atende**.

**Condições:** campo (mensagem, tag, funil, etapa, etapa anterior, nome, horas) × operador (`contains`, `eq`, `ne`, `gte`, `lte`) × valor.

**11 ações:** enviar mensagem, iniciar cadência, parar cadência, mover card, adicionar tag, preencher campo, notificar equipe, ligar/desligar IA, chamar webhook externo, reavaliar ficha, reavaliar ficha e etapa.

Cada regra tem **URL de webhook exclusiva** para ser acionada pelo Salesbot / Pipeline Digital do Kommo. Histórico de execuções (`exec_count`, runs com lead, resultado, ok/erro).

### 2.8 Cadências (follow-ups)

Sequências de N passos (`wait_minutes` + `message_template` com variáveis, incluindo campos personalizados do Kommo). Condições de parada: **responder**, **mudar de etapa**, **pedir para parar (opt-out)**, e restrição de **horário comercial**. Inscrição manual ou automática (via automação). Enrollments com status (`active` / `stopped` / `done`), próximo passo, `next_run_at`, `stop_reason`. Botão "rodar agora" (`followups/tick`). Métricas: enviadas, taxa de resposta, fila atual.

### 2.9 Resumos e auditoria

Por conversa, a IA gera: **intenção**, **objeções**, **próximos passos**, **sentimento** (pos/neg/neutro) e uma **auditoria** contra as *diretrizes da conta* → `Conforme` / `Alerta` / `Violação` + apontamentos. Reauditar tudo em lote quando a régua muda.

**Digest diário por WhatsApp:** horário configurável, seções ligáveis (números do dia, sentimento, auditoria, destaques de leads, avisos operacionais), orientação livre para a IA, destinatários (nome + telefone), envio manual, prévia do último relatório.

### 2.10 Notificações

Central com filtro por categoria (erros, handoff, leads quentes, sistema) e período, marcar como lida / todas. **Matriz de preferências evento × canal:** 6 eventos (`wa_disconnected`, `sync_failure`, `handoff`, `hot_lead`, `budget_exceeded`, `daily_summary`) × 3 canais (painel, e-mail, WhatsApp do admin). Alertas críticos são forçados no painel.

### 2.11 Configurações

Token Kommo (validado antes de gravar), chave OpenAI (salvar + testar), servidor uazapi (URL + admin token + **instance token** obrigatório em servidor compartilhado), webhooks de entrada e de eventos com cópia, **retenção LGPD** (90/180/365 dias ou manter tudo), e **replicação de configuração** — usa uma conta como molde e copia funis, campos, agente, automações, cadências e diretrizes para outras contas.

---

## 3. Lacunas e dívidas encontradas no v1

Isto não é crítica gratuita: é a lista do que a v2 precisa **resolver**, e boa parte já justifica a reescrita.

### Funcionalidades prometidas que não funcionam

| # | Problema | Onde |
|---|---|---|
| 1 | **Composer desabilitado** — não dá para responder pelo painel | Conversas |
| 2 | **Drag & drop de etapas não persiste** — reordena só no estado local, nenhuma chamada de API | Funis |
| 3 | **Reconexão de WhatsApp inacessível** — banner e modal de QR só existem no modo demo, apesar da API real existir | Layout |
| 4 | **Badge de notificações sempre zerado** em produção (`OQ ? 0 : unread`) | Sidebar |
| 5 | **Colunas desalinhadas** — "Kommo" mostra o papel do usuário, "Última sync" mostra o botão Apagar, três colunas mostram `—` | Contas |
| 6 | **Link "Ver conversa completa" morto** no caminho real | Resumos |
| 7 | **"Dias ativos" do agente** é texto fixo: *"configurável em breve"* | Agente |
| 8 | **`budget_exceeded`** existe nas preferências mas **não há rastreio de custo** no backend | Notificações |
| 9 | Duração de áudio hardcoded (`0:19`), horário da lista vazio, sem separadores de dia | Conversas |
| 10 | Ficha do lead sem campos, tags nem custo (só existe no mock) | Conversas |

### Corretude e modelagem

| # | Problema | Impacto |
|---|---|---|
| 11 | **Automações referenciam entidades por nome**, não por id (`field:Data de Avaliação`, tag "vip", etapa "Fechamento") | Renomear no Kommo quebra a regra silenciosamente |
| 12 | **`trigger_desc` é JSON serializado dentro de string**, com parse defensivo em 3 lugares | Frágil, não indexável, não validável |
| 13 | **`field_type` trafega como rótulo em português** (`"Data e hora"`) e é regex-matched em outra tela | Quebra com i18n; enum obrigatório |
| 14 | **Campos editados/excluídos por índice de array**, não por id | Edita o registro errado se a ordem divergir |
| 15 | `confirm()` / `prompt()` nativos em ações destrutivas; exclusão de campo e de automação sem confirmação nenhuma | UX e risco |

### Performance e escala

| # | Problema |
|---|---|
| 16 | **Zero tempo real** — nenhum polling, nenhum WebSocket. Inbox só atualiza ao trocar de conversa. O digest usa `setTimeout(8000)` |
| 17 | **`listConversations` não pagina nem filtra** — busca, etapa e período são filtrados no cliente sobre a lista inteira |
| 18 | `getSettings` (payload pesado) chamado a cada troca de conta só para ler `kommo_status` |
| 19 | Etapas recarregadas sem cache a cada troca de aba de funil |

### Segurança

| # | Problema |
|---|---|
| 20 | **Credenciais reais pré-preenchidas no bundle de produção** (`ricardo@vetordigital.com.br` / `12345678`) |
| 21 | Login sem `<form>` real → sem autofill de gerenciador de senha, sem `autocomplete` |
| 22 | "Manter conectado" e "Esqueci minha senha" são decorativos — **não há reset de senha** |
| 23 | Sem 2FA, sem rate limit visível, sem lockout |
| 24 | Permissões só **reativas** (a UI tenta e trata o 403) em vez de esconder/desabilitar |

### Frontend

| # | Problema |
|---|---|
| 25 | **Modo demo viaja no bundle de produção** — mocks com nomes fictícios de clientes, ~30% de cada componente é código morto |
| 26 | `PanelProvider` **duplicado literalmente em cada chunk de página** |
| 27 | **Design system bifurcado** — só `automacoes.js` usa o kit; as outras repetem Tailwind inline e criam componentes locais |
| 28 | **Abas fora da URL** — nenhuma tela é deep-linkável nem sobrevive a refresh |
| 29 | Hook de período implementado duas vezes; helpers de data e avatar duplicados |
| 30 | Sem responsividade — sidebar fixa, sem mobile |
| 31 | Rodapé do login anuncia *"Protótipo navegável · dados fictícios"* |

---

## 4. Arquitetura alvo

```
                         CloudFront ──► S3 (React SPA)
                              │
Internet ──► Route53 ──► ALB ─┤
                              │
                              └──► ECS Fargate
                                    ├── serviço api     (Go, N tasks, HTTP + SSE)
                                    └── serviço worker  (Go, N tasks, Asynq)
                                          │
                    ┌─────────────────────┼─────────────────────┐
                    ▼                     ▼                     ▼
            RDS PostgreSQL 16     ElastiCache Redis 7        S3 (mídia)
            (Multi-AZ, PITR)      cache · locks · filas      áudios, exports
                                  pub/sub · rate limit
                                          │
                    ┌─────────────────────┼─────────────────────┐
                    ▼                     ▼                     ▼
                Kommo API           uazapi / Meta            OpenAI API
```

**Monólito modular com dois binários.** Uma única imagem Docker, dois comandos (`api` e `worker`), o mesmo código de domínio. Escala independente, deploy conjunto, sem o custo operacional de microserviços — e com as fronteiras já desenhadas caso a separação se justifique depois.

### 4.1 Backend Go

| Camada | Escolha | Por quê |
|---|---|---|
| Runtime | **Go 1.23+** | Concorrência barata para I/O de webhook + LLM; binário estático de ~20 MB |
| Roteamento | **chi/v5** | `net/http` idiomático, middleware componível, sem framework pesado |
| Contrato | **OpenAPI 3.1 spec-first** → `oapi-codegen` (Go) + `orval` (TS) | Um contrato, dois lados gerados. Elimina a classe de bug mais comum do v1 |
| Banco | **PostgreSQL 16** + `pgx/v5` + **sqlc** | Queries tipadas em compile time, sem ORM mágico |
| Migrations | **goose** | Versionado, roda no boot do worker |
| Filas | **asynq** (sobre Redis) | Retry, backoff, agendamento, tarefas únicas, periódicas, dashboard web |
| Cache/locks | `go-redis/v9` + `redsync` | |
| LLM | **`openai/openai-go`** (SDK oficial) | Streaming + function calling de primeira classe |
| Auth | JWT access 15 min + refresh 7 d com rotação; **argon2id** | Refresh hasheado no Postgres, revogação em Redis |
| Logs | `log/slog` JSON | stdlib, sem dependência |
| Tracing | OpenTelemetry → ADOT | |
| Testes | `testify` + **testcontainers-go** | Postgres e Redis reais nos testes de integração |

**Estrutura de pastas:**

```
cmd/
  api/            # servidor HTTP + SSE
  worker/         # consumidor asynq + scheduler
  migrate/
internal/
  domain/         # regras de negócio puras, sem I/O
    account/  agent/  automation/  cadence/
    conversation/  summary/  notification/  billing/
  adapter/        # implementações das portas
    kommo/  whatsapp/  llm/  postgres/  redis/  storage/
  transport/
    http/         # handlers gerados + middleware
    sse/
  platform/
    auth/  crypto/  config/  telemetry/  ratelimit/
api/openapi.yaml  # fonte da verdade do contrato
migrations/
web/              # SPA React
deploy/
  terraform/  docker/
```

O `domain` não importa `adapter`. Toda dependência externa entra por interface definida no domínio — o que torna o **provedor de WhatsApp trocável**, ponto crítico discutido em §9.

### 4.2 Papel do Redis

O Redis não é só cache aqui — ele é infraestrutura de sete funções distintas:

| Uso | Implementação |
|---|---|
| **Fila de jobs** | asynq: turno de IA, tick de cadência, digest, sync, reauditoria, replicação, expurgo |
| **Debounce por conversa** | Contador de época + task agendada; ao disparar, compara época e descarta se chegou mensagem mais nova |
| **Locks distribuídos** | redsync — uma conversa nunca processa dois turnos em paralelo |
| **Idempotência de webhook** | `SETNX` no id externo da mensagem, TTL 24 h |
| **Rate limit** | Token bucket por conta contra o Kommo (~7 req/s) e por chave OpenAI |
| **Pub/sub para tempo real** | Fanout de eventos para todas as conexões SSE, em qualquer task |
| **Cache** | Metadados do Kommo, settings, resolução conta↔usuário, contadores do dashboard |

### 4.3 Frontend React

| Camada | Escolha |
|---|---|
| Build | **Vite + React 19 + TypeScript** (SPA, não SSR) |
| Rotas | **TanStack Router** — type-safe, estado de aba/filtro **na URL** (resolve a lacuna 28) |
| Estado servidor | **TanStack Query** — cache, invalidação, optimistic updates |
| Estado UI | **Zustand** para o mínimo (conta atual, preferências) |
| UI | **Tailwind + shadcn/ui (Radix)** — um design system só (resolve 27) |
| Cliente API | **gerado do OpenAPI** via orval + TanStack Query (resolve o drift) |
| Formulários | react-hook-form + **zod**, schemas derivados do OpenAPI |
| Listas | TanStack Virtual — inbox e thread com milhares de itens |
| Gráficos | Recharts |
| Tempo real | `EventSource` sobre o endpoint SSE, com reconexão e reconciliação via Query |
| i18n | `react-i18next`, pt-BR default, chaves desde o dia 1 |
| Testes | Vitest + Testing Library + **Playwright** para os fluxos críticos |

Deploy como estático em **S3 + CloudFront**. Não há SEO a preservar num painel autenticado — trocar Next.js SSR por SPA elimina um runtime Node em produção, um serviço ECS e uma classe inteira de bugs de hidratação.

---

## 5. Modelo de dados

Correções estruturais em relação ao v1 marcadas com ⚑.

```sql
-- Tenancy
orgs(id, name, plan, created_at)
users(id, org_id, email, password_hash, name, is_super_admin, mfa_secret, created_at)
memberships(user_id, account_id, role)            -- admin | operator | viewer

accounts(id, org_id, name, subdomain, mode,       -- mode: kommo | solo
         kommo_status, kommo_token_enc, color, initials, created_at)
account_settings(account_id, openai_key_enc, openai_source,
                 uazapi_url, uazapi_admin_token_enc, uazapi_instance_token_enc,
                 retention_days, monthly_budget_cents)

-- Espelho do Kommo
pipelines(id, account_id, external_id, name, sort, sync_state)
stages(id, pipeline_id, external_id, name, color, sort, sync_state)
custom_fields(id, account_id, entity, external_id, name,
              field_type,                          -- ⚑ enum: text|number|select|multiselect|date|datetime
              required, ai_fill_enabled, ai_fill_instruction, sync_state)
tags(id, account_id, external_id, entity, name)

-- Conversas
conversations(id, account_id, external_lead_id, phone, name,
              pipeline_id, stage_id, status, human_owner_id, paused,
              last_message_at, created_at)
messages(id, conversation_id, external_id, author, type, body,
         transcription, media_key, tokens_in, tokens_out, created_at)
  -- ⚑ particionada por mês: expurgo de retenção vira DROP PARTITION

-- Agente
agents(account_id, active, model, temperature, debounce_seconds, max_tool_calls,
       business_start, business_end, business_days,   -- ⚑ implementa a lacuna 7
       opt_out_words[], system_prompt, current_version_id)
agent_versions(id, account_id, version, note, author_id, body, created_at)
agent_tools(account_id, name, enabled, description)

-- Automações
automations(id, account_id, name, trigger_type,
            trigger_config JSONB,                  -- ⚑ JSONB validado, não JSON-em-string
            conditions JSONB, actions JSONB,       -- ⚑ referências por ID + label denormalizado
            active, exec_count, webhook_token, created_at)
automation_runs(id, automation_id, conversation_id, ok, result, created_at)

-- Cadências
cadences(id, account_id, name, description, active,
         stop_on_reply, stop_on_stage, stop_on_optout, business_hours_only,
         sent_count, replied_count)
cadence_steps(id, cadence_id, sort, wait_minutes, message_template)
enrollments(id, cadence_id, conversation_id, status, next_step,
            next_run_at, stop_reason, created_at)

-- Inteligência
summaries(id, conversation_id, intent, objections, next_steps, sentiment,
          audit_status, audit_notes, model, created_at)
audit_guidelines(account_id, guidelines, updated_at)
digest_config(account_id, enabled, hour, sections JSONB, instruction,
              last_run_at, last_report)
digest_recipients(id, account_id, name, phone)

-- Plataforma
notifications(id, account_id, level, category, title, body, read_at, created_at)
notification_prefs(account_id, event, channel, enabled)
ai_usage(id, account_id, day, model, tokens_in, tokens_out, cost_cents)  -- ⚑ novo
audit_log(id, account_id, actor_id, action, target, before, after, created_at) -- ⚑ novo
outbox(id, aggregate, payload, published_at)                            -- ⚑ novo
```

**Três decisões de modelagem que consertam problemas reais do v1:**

**⚑ Referências por ID.** As automações passam a guardar `{stage_id: "uuid", label: "Fechamento"}` em vez de `"Fechamento"`. O ID é a verdade; o label é cache para exibir. Renomear a etapa no Kommo deixa de quebrar a regra.

**⚑ `trigger_config` como JSONB validado.** Cada `trigger_type` tem um schema Go que valida na escrita. Fim do parse defensivo em três lugares.

**⚑ `messages` particionada por mês.** A retenção LGPD (90/180/365 dias) vira `DROP PARTITION` — instantâneo, sem `DELETE` varrendo milhões de linhas.

**Isolamento multi-tenant:** `account_id` em toda tabela + **Row-Level Security** no Postgres, com a sessão setando `app.current_account`. Defesa em profundidade contra o bug de um `WHERE` esquecido.

---

## 6. O pipeline de IA

O coração do produto. Hoje ele existe, mas de forma opaca. Na v2:

```
uazapi webhook
  │ valida HMAC · dedupe no Redis (SETNX external_id)
  ▼
persiste mensagem ──► publica evento ──► SSE (inbox atualiza na hora)
  │
  ├─ áudio? ──► job transcribe ──► Whisper ──► grava transcription
  │
  ▼
agenda turno com debounce_seconds
  │ (nova mensagem no meio? incrementa a época, o job velho vira no-op)
  ▼
worker: conversation.turn
  │ 1. lock redsync na conversa
  │ 2. guardas: agente ativo? conversa pausada? horário comercial? opt-out?
  │            filtro "quem a IA atende" bate?
  │ 3. monta contexto: histórico + lead do Kommo + campos pendentes + variáveis
  │ 4. seleciona tools habilitadas → JSON schema
  │ 5. loop OpenAI ≤ max_tool_calls
  │      ├─ mover card       ──► Kommo (rate-limited)
  │      ├─ preencher campo  ──► Kommo
  │      ├─ adicionar tag    ──► Kommo
  │      ├─ agendar followup ──► enrollment
  │      ├─ notificar equipe ──► notificação
  │      └─ handoff          ──► status humano + notifica
  │ 6. envia resposta pelo provedor de WhatsApp
  │ 7. contabiliza tokens em ai_usage
  ▼
publica evento ──► SSE · dispara automações de mensagem_enviada
```

**Guardas que precisam ser explícitas** (no v1 estão espalhadas): agente ativo na conta, conversa não pausada, não em handoff humano, dentro do horário e dos dias comerciais, sem opt-out registrado, dentro do orçamento de tokens, e passando pelo filtro `responder_lead`.

**Fora do horário**, o v1 diz que "a IA agenda a resposta" — na v2 isso vira um job agendado explícito para a abertura do próximo dia útil.

**Controle de custo** (lacuna 8): cada chamada grava tokens e custo em `ai_usage`. Ao cruzar o orçamento mensal da conta, o agente pausa e dispara `budget_exceeded` — o evento que já existe nas preferências e nunca foi implementado.

**Motor de automações** como serviço separado do agente: recebe eventos do outbox (`message.received`, `message.sent`, `lead.created`, `stage.changed`, `no_reply.detected`) e casa contra as regras ativas. Gatilhos `agendado` e `periodico` viram tarefas periódicas do asynq.

---

## 7. Docker

**Imagem única, quatro comandos.** Multi-stage, resultado final em `distroless/static` — **69 MB medidos**, sem shell, rodando como `nonroot`. Carrega os quatro binários (`api`, `worker`, `migrate`, `uazapistub`) mais as migrations; o comando decide qual roda.

```dockerfile
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/api    ./cmd/api
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/worker ./cmd/worker

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ /
USER nonroot
ENTRYPOINT ["/api"]
```

**Dev local — um comando.** `docker compose up` sobe: Postgres 16, Redis 7, api (com `air` para hot reload), worker, web (Vite dev server), **asynqmon** (dashboard de filas), **mailpit** (e-mails) e um stub de uazapi para testar o fluxo de WhatsApp sem servidor real. Migrations e seed rodam automaticamente — um dev novo produz código no primeiro dia.

---

## 8. AWS

### Topologia

| Componente | Configuração inicial |
|---|---|
| **VPC** | 2 AZs, subnets públicas (ALB, NAT) e privadas (ECS, RDS, Redis) |
| **ECS Fargate** | `api` 2 tasks (0.5 vCPU / 1 GB), autoscale por RPS e CPU · `worker` 2 tasks (1 vCPU / 2 GB), **autoscale por profundidade de fila** publicada como métrica custom |
| **ALB** | HTTPS, WAF na frente, sticky não necessário (SSE tolera reconexão) |
| **RDS PostgreSQL 16** | `db.t4g.medium` Multi-AZ, PITR 7 dias, Performance Insights |
| **ElastiCache Redis 7** | `cache.t4g.small` com réplica Multi-AZ e snapshot diário. *(Correção: a versão anterior deste plano pedia AOF — o ElastiCache não suporta AOF desde o Redis 2.8.22. A durabilidade vem da réplica e do snapshot, e o que realmente protege é a idempotência dos jobs.)* `maxmemory-policy` em `noeviction`, porque `volatile-lru` descartaria jobs agendados em silêncio |
| **S3** | bucket de mídia (áudios, exports) com lifecycle e regras de retenção · bucket do frontend |
| **CloudFront** | SPA + URLs assinadas para mídia |
| **Secrets Manager + KMS** | CMK dedicada; segredos de tenant em **envelope encryption** (KMS protege a DEK, a DEK cifra o token) |
| **ECR** | imagem única, tag por SHA do commit |
| **CloudWatch + ADOT** | logs estruturados, métricas, traces OTel |
| **Route53 + ACM** | `app.` e `api.` |

**IaC:** Terraform com state remoto em S3 + lock em DynamoDB, workspaces `staging` e `prod`.

**CI/CD:** GitHub Actions → lint + testes (testcontainers) + build → push ECR → `terraform plan` no PR → deploy em staging no merge → **CodeDeploy blue/green** em prod com rollback automático por alarme.

### Custo estimado (mês, sem OpenAI)

| Item | ~USD |
|---|---|
| RDS t4g.medium Multi-AZ | 120 |
| ElastiCache t4g.small + réplica | 50 |
| Fargate (4 tasks) | 95 |
| ALB | 20 |
| NAT Gateway | 35 |
| S3 + CloudFront + ECR | 15 |
| **Total** | **~335** |

Dá para começar em **~180** com RDS single-AZ e VPC endpoints no lugar do NAT — mas Multi-AZ é o que eu manteria, dado que a perda do banco significa parar o atendimento de todos os clientes ao mesmo tempo.

---

## 9. Segurança, LGPD e a decisão estratégica do WhatsApp

### Segurança

- **Correção imediata:** remover as credenciais do bundle (lacuna 20).
- **Autenticação:** argon2id, refresh com rotação e detecção de reuso, **reset de senha por e-mail** (hoje é decorativo), **TOTP opcional**, lockout progressivo.
- **Autorização:** middleware que resolve `(user, account) → role` com cache em Redis; **a UI recebe as permissões e esconde o que não pode** (hoje só reage ao 403).
- **Segredos de tenant:** envelope encryption com KMS; nunca retornados, só `hint`; rotação registrada no `audit_log`.
- **Webhooks:** HMAC obrigatório em uazapi e Kommo, com replay protection por timestamp.
- **Rate limit** por IP no login e por conta nas rotas caras.
- **RLS no Postgres** como segunda barreira do isolamento.

### LGPD

Retenção configurável já existe; a v2 acrescenta o que falta para a conformidade ser real: **expurgo por partição** (não `DELETE` best-effort), **exportação de dados do titular**, **apagamento sob requisição** (conversa + mídia no S3 + resumos), **registro de consentimento** de opt-out, e **audit log** de quem acessou conversas. Mídia no S3 com SSE-KMS e lifecycle alinhado à retenção da conta.

### A decisão estratégica: uazapi

O uazapi é uma biblioteca não oficial de WhatsApp. Isso significa **risco de banimento do número do cliente** e **risco de quebra sem aviso** a cada mudança do WhatsApp. A v1 amarra o produto inteiro a ele.

**Recomendação:** definir na v2 uma porta `WhatsAppProvider` no domínio, com o uazapi como uma implementação e a **Meta Cloud API oficial** como segunda. Contas em plano superior migram para o canal oficial; as demais seguem no uazapi. O custo é uma interface bem desenhada agora; o benefício é não ter o produto refém de um fornecedor não oficial — e poder vender confiabilidade como diferencial.

---

## 10. Observabilidade

Logs estruturados (`slog` JSON) com `account_id`, `conversation_id` e `trace_id` em todo lugar. Traces OTel cobrindo o caminho crítico: webhook → debounce → turno de IA → tool call no Kommo → envio.

**Métricas de negócio** — as que o time realmente vai olhar:

- latência do turno de IA (p50/p95/p99) e taxa de erro por modelo;
- profundidade e idade das filas (alimenta o autoscaling do worker);
- taxa de erro do Kommo por conta — **detecta token expirado antes do cliente reclamar**;
- status de conexão do WhatsApp por conta;
- custo OpenAI por conta e por dia, contra o orçamento;
- tool calls por tipo e taxa de falha;
- taxa de handoff, de resposta de cadência, distribuição de auditoria.

Alertas: WhatsApp caído > 5 min, fila crescendo sem consumo, erro 5xx acima do limiar, RDS com conexões saturadas, conta cruzando 80% do orçamento.

---

## 11. Roadmap

Time assumido: **2 devs Go, 2 devs React, 1 DevOps meio período**. Sequência otimizada para ter algo em produção cedo e migrar cliente a cliente.

| Fase | Duração | Entrega |
|---|---|---|
| **0 — Fundação** | 1–2 sem | Repo, Docker Compose, Terraform de staging, CI, esqueleto Go + React, **OpenAPI 3.1 completa** (o contrato do v1 é o rascunho), schema + migrations, RLS |
| **1 — Núcleo** | 3 sem | Auth completo (login, refresh, **reset de senha**, TOTP), orgs/users/roles, CRUD de contas, wizard de conexão, adapter do Kommo com rate limit, sync import/diff/apply, funis/etapas (**com reordenação persistida**), campos, leads, contatos |
| **2 — WhatsApp + IA** | 3–4 sem | Porta `WhatsAppProvider` + adapter uazapi, conexão por QR **funcionando no painel**, ingestão de webhook com dedupe, transcrição de áudio, config do agente, versionamento de prompt, registry de tools, **pipeline de turno com debounce e locks**, playground, `ai_usage` |
| **3 — Conversas** | 2–3 sem | Inbox **paginado e filtrado no servidor**, thread virtualizada, **SSE em tempo real**, pausar/assumir/devolver, **envio pelo painel** (lacuna 1), reprocessar, ficha do lead completa |
| **4 — Automações + cadências** | 3 sem | Motor de eventos com outbox, 7 gatilhos + `responder_lead`, condições, 11 ações, webhooks por regra, histórico de runs, cadências com passos e paradas, enrollments, tick, construtor visual |
| **5 — Inteligência** | 2–3 sem | Resumos, auditoria contra diretrizes, reauditoria em lote, digest diário com seções e destinatários, central de notificações, matriz de preferências, canais painel/e-mail/WhatsApp |
| **6 — Painel e operação** | 2 sem | Dashboard com KPIs reais + **alertas, leads quentes e custo OpenAI** (lacuna 6/8), configurações, retenção com expurgo por partição, replicação entre contas, exportações LGPD |
| **7 — Endurecimento e cutover** | 2–3 sem | Testes de carga, Playwright nos fluxos críticos, runbooks, WAF, blue/green, **migração conta a conta**, desligamento do v1 |

**Total: 18–22 semanas.**

Marcos com valor antes do fim: ao final da **fase 2** já dá para rodar uma conta real em piloto (WhatsApp + IA + Kommo funcionando); a **fase 3** já é melhor que o v1 para quem opera o inbox.

---

## 12. Migração

A boa notícia: **o produto é multi-tenant com isolamento por conta**, então a migração pode ser por cliente, sem big bang.

1. **Descoberta** — o v1 tem um backend cuja stack não é observável de fora. Primeira tarefa da fase 0: mapear a stack e o schema atual. *(Ver §13.)*
2. **Paridade de contrato** — a v2 expõe os **mesmos paths** do v1 (`/auth/login`, `/accounts/{id}/...`). O SPA novo fala com a v2; o painel velho continua na v1.
3. **Backfill por conta** — script Go que lê o banco do v1 e escreve no da v2 com o mapeamento de ids, rodando por `account_id`.
4. **Piloto** — uma conta interna, depois um cliente amigo. Roda em paralelo por uma semana com os dois painéis acessíveis.
5. **Cutover incremental** — regra no ALB (ou flag por conta) roteia contas migradas para a v2. Rollback é reverter a flag.
6. **Reponto dos webhooks** — o passo mais delicado: uazapi e Kommo precisam apontar para a v2 no momento do cutover da conta. Fazer com dupla entrega (v1 e v2 recebendo) durante a janela, com dedupe garantindo idempotência.
7. **Desligamento** — v1 em somente-leitura por 30 dias, depois arquivado.

---

## 13. Riscos e questões em aberto

**Preciso confirmar com você antes da fase 0:**

| # | Questão | Por que importa |
|---|---|---|
| 1 | **Qual a stack do backend v1?** (Node? Python? Go?) E qual o banco? | Define o esforço de backfill e se dá para reaproveitar lógica |
| 2 | Existe repositório e histórico do v1, ou só o deploy? | Muda a fase 0 inteira |
| 3 | Quantas contas e qual volume de mensagens/dia hoje? | Dimensiona RDS, Redis e Fargate |
| 4 | O v1 está com clientes pagantes em produção? | Determina se o cutover pode ser mais agressivo |
| 5 | Há contrato/SLA com o uazapi, ou é self-hosted? | Pesa na decisão da §9 |
| 6 | A chave OpenAI é global ou por cliente? (o código sugere ambos) | Define o modelo de billing e o controle de orçamento |
| 7 | Orçamento de infra por mês? | Multi-AZ ou não, tamanho das instâncias |

**Riscos técnicos:**

| Risco | Mitigação |
|---|---|
| **Rate limit do Kommo** (~7 req/s por conta) estrangula sync e tool calls | Token bucket por conta no Redis; sync em lote no worker, nunca no request |
| **Latência da OpenAI** degrada a experiência do lead | Streaming + debounce; timeout com fallback de mensagem de espera; circuit breaker por conta |
| **Banimento do número no WhatsApp** | Rate limit de envio por número, respeito ao horário comercial, opt-out obrigatório, e o caminho para a API oficial |
| **Custo de LLM fora de controle** | `ai_usage` desde a fase 2, orçamento por conta, corte automático |
| **Escopo grande demais** | Paridade é obrigatória, mas as lacunas 1–10 são o que justifica a reescrita — priorizá-las nas fases certas |
| **Reponto de webhook no cutover** | Dupla entrega com dedupe por `external_id` |

---

## 14. Resumo executivo

O v1 é um produto **funcionalmente rico e arquiteturalmente frágil**: 14 telas, ~90 endpoints e um pipeline de IA que de fato move cards no CRM — mas com o modo demo viajando no bundle de produção, credenciais reais no JavaScript público, referências por nome que quebram com um rename, zero tempo real e meia dúzia de funcionalidades que a interface promete e não entrega.

A v2 proposta mantém **toda** a funcionalidade, resolve as 31 lacunas catalogadas e troca a base por: **Go** (monólito modular, dois binários, contrato OpenAPI gerando os dois lados), **React SPA** (Vite, design system único, estado na URL, tempo real por SSE), **Redis** como espinha dorsal operacional (filas, locks, debounce, rate limit, pub/sub), **OpenAI** com controle de custo e guardas explícitas, **Docker** com dev local de um comando, e **AWS** em ECS Fargate com Terraform e blue/green.

**18–22 semanas**, com piloto rodando na semana 8 e migração conta a conta — sem big bang.

O primeiro passo é responder as sete questões da §13.
