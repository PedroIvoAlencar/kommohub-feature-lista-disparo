# Prompt — camada de monetização do KommoHub v2

> Cole este documento no início da sessão de desenvolvimento. Ele define o
> escopo, as decisões já tomadas e o critério de aceite. Não é um convite a
> redesenhar o modelo comercial: isso já foi decidido e está na §2.

---

## 1. Contexto

O KommoHub é um SaaS multi-tenant vendido para **agências**. No modelo de dados
isso já está expresso: `orgs` é a agência, `accounts` são os clientes dela, e
`memberships` liga usuário a conta com papel. Leia a §1 e a §2 do
[PLANO-V2.md](../PLANO-V2.md) antes de começar.

Parte da fundação de cobrança já existe e **deve ser reaproveitada, não
reinventada**:

| O que existe | Onde | O que falta |
|---|---|---|
| `orgs.plan` — enum `trial/starter/pro/enterprise` | `migrations/00002_tenancy.sql:18` | Ninguém consulta. Nenhum handler impõe limite. |
| `ai_usage` — rollup diário por (conta, dia, modelo) com `cost_cents` | `migrations/00010_platform.sql:86` | Guarda **custo**, não **preço de venda**. |
| `account_settings.monthly_budget_cents` + evento `budget_exceeded` | `migrations/00003_accounts.sql:118` | Corta o agente, mas não fatura nada. |
| `openai_key_source` — `account` \| `global` | `migrations/00001_extensions_and_enums.sql` | Não há decisão de cobrança amarrada nela. |
| `GET /accounts/{id}/usage`, `PUT /accounts/{id}/budget` | `api/openapi.yaml:550` e `:582` | Existem por conta; falta a visão da org. |
| `audit_log` com `account_id` NULLABLE, previsto para "troca de plano" | `migrations/00010_platform.sql` | Nenhum evento de billing escreve nele. |

---

## 2. Decisões comerciais já tomadas

Implemente conforme abaixo. Se discordar de alguma, **diga antes de codar** — não
mude por conta própria.

1. **Preço em duas partes:** assinatura de plataforma por **conta conectada** +
   **consumo de IA** cobrado com markup sobre o custo real.
2. **A chave da OpenAI é global (da plataforma) por padrão.** `openai_key_source
   = 'account'` (BYOK) fica restrito ao plano `enterprise`, que paga plataforma
   mais cara justamente por não gerar receita de consumo.
3. **O assinante é a org, não a conta.** Fatura, plano, limite e inadimplência
   são da agência. A conta é a unidade de *medição* e de *limite*.
4. **Trial é de verdade:** `orgs.plan = 'trial'` já é o default. Trial tem prazo,
   teto de contas e teto de consumo, e ao expirar bloqueia escrita — nunca apaga
   dado, nunca desconecta WhatsApp em silêncio.
5. **Cobrança em BRL com Pix e boleto**, não só cartão. No Brasil, cartão sozinho
   custa churn.
6. **O gateway é o Asaas.** Produção em `https://api.asaas.com/v3`, sandbox em
   `https://api-sandbox.asaas.com/v3`. Todo o desenvolvimento e os testes de
   integração rodam no sandbox; a chave de produção só entra via Secrets Manager.

---

## 3. Regras do projeto que pegam exatamente aqui

Além do [CLAUDE.md](../CLAUDE.md), que vale integralmente:

**Billing é plano de controle — use `InTx`, não `InTenantTx`.** As tabelas novas
são penduradas em `org_id`, não em `account_id`, e por isso **não** levam RLS —
pelo mesmo motivo documentado no cabeçalho de `migrations/00011_rls.sql` para
`orgs` e `users`. Escreva esse "por quê" no comentário da migration nova; quem
ler daqui a um ano vai perguntar.

**Dinheiro em inteiro, e cuidado com a moeda.** `ai_usage.cost_cents` está em
**centavos de USD** (é o comentário da coluna). A fatura sai em **centavos de
BRL**. Logo, toda fatura precisa gravar a **cotação usada** no fechamento —
snapshot, nunca recálculo. Pelo mesmo motivo o markup e o preço unitário do plano
são congelados no item da fatura: reprocessar uma fatura de três meses atrás com
a tabela de preços de hoje é um bug de auditoria.

**O webhook do Asaas é idempotente E precisa ser rápido.** Duas razões, ambas
documentadas pelo Asaas:

- a entrega é **at-least-once** — dedupe pelo `id` do evento (`evt_…`), como já é
  feito nos webhooks dos provedores de WhatsApp. Um pagamento não pode creditar
  duas vezes;
- a fila é **sequencial e global**, e **15 falhas consecutivas pausam a fila
  inteira** da conta Asaas, com os eventos retidos por no máximo 14 dias. Ou
  seja: um handler lento ou com bug não atrasa um pagamento — para de entregar
  *todos*.

Portanto o handler é um **receptor fino**: valida o header `asaas-access-token`,
persiste o evento cru, responde `200` e devolve o processamento para a fila
(Asynq). Nada de chamar Kommo, OpenAI ou qualquer coisa de rede dentro do
handler. Responda `2xx` inclusive para evento que você decidiu ignorar — qualquer
outra coisa conta como falha na régua das 15.

Monitore `webhook.interrupted`: se a fila pausar, o alerta tem que chegar antes
do cliente reclamar que pagou e continua bloqueado.

**Contrato primeiro.** Edite `api/openapi.yaml`, rode `make gen`, só então
implemente. Adicione a tag `billing` na lista de tags com uma descrição no mesmo
tom das outras.

**A chave de API do gateway nunca volta pro navegador** — vale a mesma regra dos
segredos de tenant: `crypto.Hint()` e nada mais.

**Erro é texto que o dono da agência lê.** `"Seu plano Starter permite 5 contas.
Faça upgrade em Faturamento para conectar mais uma."`, não `"plan limit
exceeded"`.

---

## 4. Escopo, em ordem

### Fase 0 — medir antes de precificar

Nada de código de produto ainda. Escreva uma query (e um comando em
`cmd/`, se ajudar) que responda, a partir do `ai_usage` de produção:

- custo médio, mediano e p95 de IA por conta/mês, em USD;
- a mesma quebra por modelo — quanto do custo é `gpt-4o` de extração de ficha
  versus turno de conversa;
- quantas contas passariam de qualquer teto candidato de consumo incluso.

**Aceite:** um número por faixa de preço, não uma estimativa. O markup e o teto
de consumo incluso de cada plano saem daqui, e não de palpite.

### Fase 1 — planos com consequência

`migrations/00012_billing.sql`:

- `subscriptions` — `org_id`, plano, status (`trialing`, `active`, `past_due`,
  `canceled`), início e fim do período corrente, ids do gateway, `trial_ends_at`.
- Limites **em código Go**, tabela-verdade única e versionada (contas máximas,
  consumo incluso, features), com `subscription_overrides jsonb` para o contrato
  negociado que foge da tabela. Limite em banco vira dado divergente.

Middleware/guard que barra ao exceder: criar conta acima do limite → 402 (ou 403
com código de erro próprio; escolha um e documente no contrato). Trial expirado →
somente-leitura.

**Aceite:** teste que cria N+1 contas num plano de N e recebe erro com mensagem
em português; teste que trial expirado bloqueia escrita e **não** bloqueia
leitura nem derruba o agente de forma silenciosa.

### Fase 2 — medidor vira fatura

- `invoices` (org, competência, status, subtotal de plataforma, subtotal de
  consumo, total, **cotação USD→BRL usada**, datas) e `invoice_items` (tipo,
  descrição, quantidade, preço unitário congelado, total).
- Job mensal de fechamento — **idempotente**, chave `(org_id, competência)`.
  Rodar duas vezes não duplica item nem cobra de novo.
- Preço de venda do consumo = `ai_usage.cost_cents` × markup do plano × cotação.

**Aceite:** teste do fechamento rodado duas vezes seguidas produzindo exatamente
uma fatura; teste de virada de mês com fuso (`America/Sao_Paulo`, não UTC) na
fronteira do dia; arredondamento de centavos sem centavo perdido.

### Fase 3 — Asaas

Porta `billing.Gateway` **no domínio** (`internal/domain/billing`), adapter em
`internal/adapter/asaas`. O domínio não conhece o Asaas — mesma regra que mantém
o provedor de WhatsApp trocável. Autenticação por header `access_token`; a chave
nunca aparece em log nem volta pro navegador.

**Não use assinatura do Asaas para o valor cheio.** O Asaas gera a cobrança do
ciclo **40 dias antes do vencimento**, e o nosso valor só existe quando o mês
fecha — metade da fatura é consumo variável de IA. Assinatura de valor fixo
gerada com 40 dias de antecedência seria sempre a fatura errada.

O desenho é o inverso: **a fatura interna é a fonte da verdade**, e o job de
fechamento da fase 2 cria **uma cobrança avulsa** (`POST /v3/payments`) com o
total do mês, `externalReference` apontando para a `invoice.id`,
`billingType: UNDEFINED` — que deixa o cliente escolher Pix, boleto ou cartão na
mesma cobrança. Quem quiser débito automático no cartão: guarde o
`creditCardToken` e cobre com ele no fechamento.

Operações da porta: garantir cliente (`/v3/customers`, dedupe por
`externalReference = org_id`), emitir cobrança da fatura, consultar,
cancelar/estornar, e aplicar evento de webhook.

Eventos que importam: `PAYMENT_CONFIRMED` e `PAYMENT_RECEIVED` → fatura paga,
assinatura volta a `active`; `PAYMENT_OVERDUE` → `past_due` e a régua de
inadimplência; `PAYMENT_REFUNDED` e os de chargeback → reabrem a fatura. Os
demais, ignore explicitamente (e responda `2xx`).

O endpoint público entra na tag `webhooks` do contrato.

**Aceite:** webhook reprocessado 3× deixa a fatura no mesmo estado; evento fora
de ordem (`PAYMENT_RECEIVED` antes de `PAYMENT_CONFIRMED`) não regride status;
handler responde em milissegundos com o Asaas fora do ar, comprovado em teste;
teste de integração contra o sandbox no caminho fatura → cobrança → pagamento.

### Fase 4 — painel

Tela **Faturamento** na org: plano atual, uso do ciclo (contas conectadas,
consumo de IA contra o incluso), faturas com status, alerta de limite próximo.

Cuidado com a invalidação de cache: use `getX...QueryKey` do orval e match por
subárvore. Chave literal `['orgs', id, ...]` não invalida nada — isso já mordeu
neste projeto.

**Aceite:** trocar de plano reflete no header de limite sem F5; `npm run
typecheck && lint && test && build` limpos.

---

## 5. Fora de escopo

Não construa, nem "só o esqueleto":

- cadastro self-service público (a agência ainda entra por convite do super admin);
- white-label / domínio próprio por agência;
- app no marketplace do Kommo;
- cobrança por resultado (por lead qualificado).

São a fase seguinte, e cada um deles muda decisões desta aqui se antecipado.

---

## 6. Decisões em aberto — confirme antes da fase 1

| # | Pergunta | Por que trava |
|---|---|---|
| 1 | O plano é cobrado por conta conectada ou por pacote de contas? | Muda a modelagem de `invoice_items` |
| 2 | Conta desconectada no meio do mês é pró-rata ou ciclo cheio? | Muda o fechamento |
| 3 | Quem já está em produção hoje entra em que plano, e a partir de quando? | Define o backfill de `subscriptions` |
| 4 | Estourou o consumo incluso: corta, ou cobra excedente? | Reusa o `budget_exceeded` de um jeito ou de outro |
| 5 | Quantos dias entre emitir a cobrança e o vencimento? E quantos dias de atraso até bloquear? | Define `dueDate` e a régua de `past_due` |

*(A escolha do gateway saiu daqui: é o Asaas, §2.6.)*

---

## 7. Pronto quer dizer

```bash
make fmt && make lint && make test && make build
```

E, no `web/`: `npm run typecheck && npm run lint && npm run test && npm run build`.

Mais: nenhuma tabela nova de cliente sem RLS; nenhum job de fechamento sem teste
de idempotência; nenhum handler fora do contrato; commits em português.
