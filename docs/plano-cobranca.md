# Plano — cobrança do KommoHub como SaaS

Modelo pedido: **cada cliente pagante é um super admin e tem os próprios
clientes**. Cobrança por **instâncias de WhatsApp** de cada cliente e pela
**replicação de configuração**.

Este documento planeja isso. A primeira seção é a que muda a ordem de tudo.

---

## 1. O bloqueio: hoje "super admin" enxerga a instalação inteira

O modelo proposto tem uma premissa que o código **não sustenta**. Não é um
detalhe a ajustar depois: é o que decide a arquitetura.

O schema que roda em produção não tem organizações. A própria consulta diz:

```sql
-- ListarTodasAsContasV1 é para o super admin. Em produção não existe a tabela
-- orgs: as contas são raiz, então "todas" quer dizer todas mesmo.
SELECT * FROM accounts ORDER BY name;
```

E o guarda de acesso confirma ([membros.go:30](../internal/transport/http/handlers/membros.go)):
quando quem chama é super admin, o servidor confere apenas que **a conta
existe** — não que ela é dele.

Ou seja: transformar cada cliente pagante em super admin, hoje, faria **cada um
enxergar e administrar os clientes de todos os outros**. Numa base de agências
que competem entre si, isso não é bug de privacidade: é o fim do produto.

`accounts` também não tem `org_id`. A separação entre pagantes simplesmente não
existe no banco.

### A bifurcação

**Caminho A — uma instalação por cliente pagante.** É o que já acontece:
dakza, agenciabs7 e zielhub são pilhas separadas, e é por isso que "super admin
vê tudo" nunca incomodou. Isolamento perfeito, custo de código zero.

Custa ~40–60 USD/mês por cliente (RDS + ALB são os itens fixos) e um deploy por
cliente a cada correção — hoje isso já é trabalho manual, com credencial trocada
na mão. Some para 5 clientes; dói em 20; inviabiliza 100.

**Caminho B — multi-tenant de verdade numa instalação só.** Custo marginal por
cliente perto de zero, um deploy para todos. Em troca, exige que **toda consulta
saiba de quem é o dado**, e um `WHERE` esquecido vaza a conversa de um cliente
para o concorrente dele.

### Recomendação

**B, com o banco fazendo a separação — não só o código.**

O caminho é entrar com `orgs` e `accounts.org_id` como DDL aditivo (o mesmo
mecanismo pelo qual `products` e as outras quatro tabelas chegaram à produção) e
ligar **Row-Level Security** por organização. O plano da v2 já projetou RLS para
o multi-tenant por conta ([migrations/00011_rls.sql](../migrations/00011_rls.sql));
aqui ela ganha a razão definitiva de existir.

Com RLS, um `WHERE` esquecido devolve **zero linhas** em vez do dado do vizinho.
Sem ela, a separação depende de revisar ~100 handlers e nunca mais errar — e
hoje mesmo, nesta base, encontramos três lugares onde uma condição faltando
passou meses despercebida.

Enquanto B não estiver pronto, **A continua sendo o caminho para vender**: a
zielhub já está no ar assim.

---

## 2. O que se cobra

Três dimensões, e elas medem coisas diferentes.

| dimensão | unidade | por que cobrar assim |
|---|---|---|
| **Instância de WhatsApp** | número conectado, por mês | é o que dá trabalho: cada número é uma sessão viva no provedor, um webhook, um par de credenciais |
| **Replicação de configuração** | por execução | é entrega de valor num evento único — monta uma conta inteira em segundos |
| **Consumo de IA** | markup sobre o custo real | é o custo marginal que varia por cliente e pode virar prejuízo silencioso |

A terceira já estava no [prompt de monetização](prompt-monetizacao.md) e continua
valendo. As duas primeiras são o que este documento acrescenta.

### Instâncias

A fonte é `whatsapp_instances`, uma linha por número, com `account_id` e
`status`. Medir é contar — mas **o que** contar tem consequência:

- **contar o que existe** cobra número cadastrado e nunca conectado;
- **contar o conectado agora** deixa o cliente desconectar na véspera do
  fechamento e não pagar o mês;
- **contar o pico do ciclo** cobra quem teve cinco números em algum momento,
  mesmo que só três no fim.

**Recomendo o pico do ciclo**, medido por uma foto diária. É o que corresponde ao
custo real: uma instância ocupou a sessão no provedor durante aquele mês, tendo
sido usada ou não. E é a única das três que não tem jogo óbvio contra ela.

A foto diária exige uma tabela nova (`instance_snapshots`: conta, dia, ativas) e
um passo no relógio que já roda de 5 em 5 minutos. Sem histórico, o fechamento
teria que confiar no estado do dia 30 — que é justamente o que o cliente pode
arrumar na véspera.

### Replicação

`ReplicateConfig` copia agente, diretrizes, campos, funis, automações e cadências
de uma conta molde para outras. Hoje ela **não deixa registro**: roda e devolve o
resultado. Para cobrar, é preciso primeiro gravar que aconteceu — conta molde,
destinos, o que foi copiado, quando e por quem.

Isso não é só contabilidade. É a trilha que responde "por que a automação deste
cliente mudou sozinha?", que hoje ninguém consegue responder.

**Uma decisão de negócio para você:** cobrar por *execução* ou por *conta de
destino*? Uma replicação para oito contas é um clique e oito onboardings. Acho
que o valor está nas contas de destino — mas isso é sua escolha, e muda a
modelagem da linha na fatura.

---

## 3. Ordem de implementação

Cada fase entrega algo verificável. As duas primeiras não escrevem código de
produto.

### Fase 0 — medir antes de precificar

Contar, na produção que já existe: quantas instâncias por conta, qual o custo de
IA por conta/mês (média, mediana, p95), quantas replicações teriam sido cobradas
no último trimestre.

**Aceite:** três números reais por faixa de preço. O preço da instância e o
markup saem daqui, não de estimativa.

### Fase 1 — a separação entre pagantes (o caminho B)

`orgs` e `accounts.org_id` por DDL aditivo, RLS por organização, e o fim do
"super admin vê tudo": passa a ser "administra a própria organização". A conta
raiz da plataforma — vocês — vira um papel à parte.

**Aceite:** um teste que loga como super admin da organização A e recebe **zero
linhas** de tudo que pertence à B — contas, conversas, automações, produtos,
mídia. Esse teste é a fase inteira; sem ele, nada do resto pode subir.

### Fase 2 — o medidor

`instance_snapshots` com a foto diária no relógio, e o registro de replicação
com sua trilha.

**Aceite:** desconectar um número no dia 20 e o fechamento ainda cobrar o mês —
o pico é o que vale. E uma replicação para três contas aparecendo como três
linhas na trilha.

### Fase 3 — planos e limites com consequência

Preço por instância, franquia de IA inclusa, teto de replicações. O limite
precisa **barrar**: hoje `orgs.plan` existe e nenhum handler o consulta.

**Aceite:** conectar a instância além do plano é recusado com uma frase que diz o
que fazer, não um 500.

### Fase 4 — fatura e Asaas

Fechamento mensal idempotente por `(org, competência)` somando as três
dimensões, cobrança avulsa no Asaas — a decisão da
[§13 do registro](decisoes.md), pelo motivo de sempre: o Asaas emite cobrança de
assinatura 40 dias antes do vencimento, e metade da nossa fatura é consumo que
ainda não aconteceu.

**Aceite:** fechar duas vezes o mesmo mês produz uma fatura só.

### Fase 5 — o painel do pagante

Onde ele vê o que está consumindo antes de receber a conta: instâncias por
cliente, consumo de IA, replicações, e o que já rodou no ciclo.

---

## 4. O que decidir antes da fase 1

| # | pergunta | trava |
|---|---|---|
| 1 | Caminho A ou B? | é a arquitetura inteira |
| 2 | Replicação cobra por execução ou por conta de destino? | modelagem da fatura |
| 3 | Instância desconectada no meio do mês: pico, pró-rata ou ciclo cheio? | o medidor da fase 2 |
| 4 | O consumo de IA continua com chave da plataforma e markup? | define se a fase 0 mede custo ou só volume |
| 5 | Os três clientes de hoje migram para a instalação compartilhada, ou ficam onde estão? | migração de dado real, com conversa de cliente |

A quinta merece atenção: dakza e agenciabs7 têm operação viva. Mesmo escolhendo
B, o razoável é **nascer com clientes novos** na instalação compartilhada e
migrar os antigos depois — ou nunca, se o custo não justificar.
