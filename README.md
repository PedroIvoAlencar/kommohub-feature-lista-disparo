# KommoHub v2

Painel que conecta contas do **Kommo CRM** ao **WhatsApp** e a um **agente de IA** que atende os leads: responde, move o card no funil, preenche a ficha, agenda follow-ups e escala para humano quando precisa.

Esta é a reescrita da v1. O plano completo — inventário de funcionalidades, as 31 lacunas encontradas na versão em produção e o roadmap — está em [PLANO-V2.md](PLANO-V2.md).

---

## Subir o ambiente local

Pré-requisitos: Docker e Docker Compose. Só isso.

```bash
cp .env.example .env
make up
```

Sobem oito serviços. Migrations e seed rodam sozinhas.

| Serviço | Onde | O que é |
|---|---|---|
| **Painel** | http://localhost:5173 | O SPA em React, com hot reload. **Comece por aqui** |
| API | http://localhost:8080 | O backend. `GET /healthz` e `GET /readyz` respondem de cara |
| Filas | http://localhost:8082 | Asynqmon: o que está agendado, o que falhou, o que está em retry |
| E-mails | http://localhost:8025 | Mailpit: os e-mails de recuperação de senha caem aqui |
| Stub do WhatsApp | http://localhost:8090 | Simula o servidor uazapi |
| Postgres | localhost:5432 | usuário, senha e banco: `kommohub` |
| Redis | localhost:6379 | |

**Login:** `admin@kommohub.local` / `kommohub123`

Na primeira subida a API leva uns três minutos compilando dentro do container
(o cache de módulos começa vazio) e o `npm install` roda junto. `make logs`
mostra o progresso; depois disso o hot reload é imediato.

Se alguma porta já estiver ocupada na sua máquina, mude no `.env` — todas as
portas do host são variáveis (`PORT_API`, `PORT_WEB`, `PORT_FILAS`…).

`make down` derruba tudo e apaga os volumes.

### Exercitar o pipeline de IA sem WhatsApp

Este é o motivo do stub existir. Para simular um lead escrevendo:

```bash
curl -X POST localhost:8090/_sim/inbound -H 'content-type: application/json' -d '{"account_id":"<uuid-da-conta>","phone":"5511999998888","text":"Oi, queria um orçamento"}'
```

O stub entrega o webhook na API exatamente como o uazapi faria. O que a IA responder aparece em `GET localhost:8090/_sim/sent` — a caixa de saída falsa. Nenhuma mensagem sai para um número real.

---

## Como o código está organizado

```
api/openapi.yaml     # o contrato. É a fonte da verdade dos dois lados
cmd/                 # api · worker · migrate · uazapistub
internal/
  domain/            # regras de negócio, sem I/O. Não importa adapter
  adapter/           # kommo · whatsapp · llm · postgres · redis · storage · queue
  transport/         # http · sse
  platform/          # auth · config · crypto · telemetry · ratelimit
migrations/          # goose. É também o schema que o sqlc lê
web/                 # o SPA
deploy/terraform/    # a infraestrutura
```

**A regra de dependência:** `domain` não conhece `adapter`. Toda integração externa entra por uma interface declarada no domínio. É o que mantém o provedor de WhatsApp trocável — hoje uazapi, amanhã a API oficial da Meta (§9 do plano).

### Dois binários, uma imagem

`api` atende HTTP e o stream de eventos; `worker` consome as filas. Compartilham todo o código de domínio e viajam na mesma imagem Docker — o comando decide qual roda. Escalam separado no ECS, deployam junto.

O inventário do que o worker faz está em `cmd/worker/main.go`, na função `registrar`. Ler aquela lista é a forma mais rápida de entender o sistema.

---

## Comandos

```bash
make help          # lista tudo
```

| | |
|---|---|
| `make build` | compila os binários em `./bin` |
| `make test` | testes com Postgres e Redis reais via testcontainers |
| `make test-short` | só os unitários, sem containers |
| `make lint` | golangci-lint |
| `make gen` | regenera o servidor Go, o cliente TS e as queries a partir dos contratos |
| `make migrate-new name=algo` | cria uma migration |
| `make psql` / `make redis-cli` | shell no banco / no Redis |

---

## Duas coisas que vale entender antes de mexer

### O Redis não é cache

Ele carrega sete funções, e três delas são primitivas do pipeline de IA (`internal/adapter/redis/client.go`):

- **Idempotência** — uazapi e Kommo reentregam webhooks. Sem a trava por id externo, a IA responde o lead duas vezes.
- **Debounce por época** — o lead manda três mensagens seguidas; a IA deve responder uma vez. Cada mensagem avança um contador e agenda um job carregando o número que viu. Ao acordar, o job compara: se a época mudou, alguém chegou depois dele e o turno é do outro. Ele sai sem fazer nada.
- **Locks** — uma conversa nunca processa dois turnos em paralelo, senão as tool calls duplicam no Kommo.

Mais fila de jobs, rate limit (o Kommo aceita ~7 req/s por conta), pub/sub para o tempo real, e cache de fato.

### O isolamento entre clientes é estrutural

Toda tabela tem `account_id` e **Row-Level Security** ligado. A aplicação abre a transação com `postgres.InTenantTx`, que fixa `app.current_account` na sessão. Uma query que esqueça o `WHERE account_id` não vaza dados de outro cliente — ela não enxerga as linhas.

Use `postgres.InTx` (sem escopo) apenas onde a operação é legitimamente cross-tenant: login, listar as contas de um usuário, jobs de plataforma.

**São duas conexões, e a diferença é o que faz tudo isso valer:**

| | Role | Para quê |
|---|---|---|
| `DATABASE_URL` | `kommohub_app` | API e worker. Sem `SUPERUSER`, sem `BYPASSRLS`, dono de nada — o único role que as policies reconhecem |
| `MIGRATIONS_URL` | dono das tabelas | Só o goose |

No Postgres, o dono de uma tabela **ignora as policies dela**. Se a aplicação conectar com o role de migração, o RLS continua todo configurado e não protege absolutamente nada — sem erro, sem aviso. É uma falha que passa em qualquer revisão de código, porque o código está certo; o errado é a string de conexão.

Para conferir que está valendo:

```bash
docker run --rm --network kommohub_default -e PGPASSWORD=kommohub_app_dev postgres:16-alpine psql -h postgres -U kommohub_app -d kommohub -tAc "SELECT count(*) FROM messages;"
```

Precisa devolver `0`. Sem contexto de conta, o role da aplicação não enxerga linha nenhuma — falha fechada.

---

## Segredos

Token do Kommo, chave da OpenAI e tokens do servidor de WhatsApp são de cada cliente e nunca voltam para o navegador — só uma dica (`····abcd`).

Guardados com envelope encryption (`internal/platform/crypto`): uma chave de dados aleatória por segredo cifra o valor com AES-GCM, e a chave mestra cifra a chave de dados. Em produção a mestra vem do KMS; em desenvolvimento é fixa no `.env` para o local rodar sem AWS.

O `aad` amarra o segredo ao dono (`account:<uuid>:kommo_token`), então um valor copiado da linha de uma conta para a de outra não abre.

**Nada de segredo real no `.env` versionado.** A v1 embarcava credenciais no bundle de produção — é a lacuna 20 do plano, e é o tipo de coisa que não se repete.

---

## Estado atual

Fase 0 do roadmap: fundação. O que existe é o esqueleto que compila, testa e sobe — os handlers da API e os jobs do worker são os próximos, na fase 1.

Veja o roadmap completo na §11 do [PLANO-V2.md](PLANO-V2.md).
