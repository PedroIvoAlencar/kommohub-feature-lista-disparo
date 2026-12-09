# Precificação — o estudo por trás dos valores da LP

Medido na produção da zielhub em 18/08/2026, com a conta do Marcio Santos como
caso real. Câmbio USD/BRL 5,20 (AwesomeAPI, 18/08 06:00).

## O que a base respondeu — e o que ela não respondeu

| medida | valor | fonte |
|---|---|---|
| conversas | 43 | `conversations` |
| mensagens | 200, sendo 58 da IA | `messages` |
| mensagens da IA por conversa | 1,35 | medido |
| mensagens por conversa | 4,6 | medido |
| tamanho médio da fala do lead | 27 caracteres | medido |
| tamanho médio da resposta da IA | 190 caracteres | medido |
| instâncias de WhatsApp | 1 | `whatsapp_instances` |
| modelo | gpt-4o-mini | `ai_agents` |
| **tokens gastos** | **0** | `conversations.cost_tokens` |

A última linha é o problema: **o medidor nunca foi instalado**. `cost_tokens`
existe e ninguém escreve nele, e `agent_actions` tem 0 linhas. Não há um único
token medido em produção.

Por isso o custo de IA aqui é **modelado**, não medido — a partir do que dá para
medir: o tamanho real do que é enviado ao modelo a cada chamada.

## O custo de IA, reconstruído

O que vai para o modelo em toda chamada, medido nesta conta:

| parte | caracteres |
|---|---|
| prompt do sistema | 35.100 |
| definição das ferramentas | 2.958 |
| catálogo (21 produtos, nome + descrição) | 7.256 |
| **contexto fixo** | **45.314** |
| histórico da conversa (4,6 mensagens) | ~460 |

A 3,7 caracteres por token (português, tokenizer o200k), são **~12.400 tokens de
entrada** por chamada e ~51 de saída.

Preço do gpt-4o-mini: US$ 0,15 por milhão de entrada, US$ 0,60 de saída.

```
entrada  12.400 × 0,15 / 1.000.000 = US$ 0,00186
saída        51 × 0,60 / 1.000.000 = US$ 0,00003
por chamada                        = US$ 0,00189
```

Com 1,35 mensagens de IA por conversa e duas chamadas por mensagem (a que pede a
ferramenta e a que responde):

**IA por conversa ≈ US$ 0,0051 ≈ R$ 0,027.**

### O que isso revela

**A IA não é o custo.** Mil conversas por mês custam R$ 27 de modelo. Quem
precifica um agente de IA achando que o modelo é o gasto principal está olhando
para o lugar errado.

**O prompt é 96% da conta.** Dos 12.400 tokens de entrada, ~12.250 são contexto
fixo reenviado a cada chamada. Duas alavancas grandes e não exploradas:

- **cache de prompt da OpenAI** — LIGADO em 18/08. Corta pela metade o preço da
  parte repetida. O que impedia não era falta de configuração (o cache é
  automático acima de 1024 tokens): era a data de hoje no prompt do sistema,
  que mudava o prefixo a cada minuto. Ela foi para o fim, e o aproveitamento
  agora vai no log de cada turno como `tokens_cache` e `cache_pct`;
- **encurtar o prompt**. São 35 mil caracteres, boa parte descrevendo 29 etapas
  do funil. Cortar pela metade corta metade da conta.

## O custo que importa

| item | por mês | origem |
|---|---|---|
| infraestrutura AWS da instalação | US$ 40–60 → **R$ 208–312** | `deploy/economico/README.md`, medido |
| IA, 1.000 conversas | **R$ 27** | modelado acima |

**O provedor de WhatsApp não entra.** O cliente contrata a uazapi direto, ou usa
a API oficial da Meta que já tem, em coexistência. Não passa pela nossa fatura,
não entra no nosso custo e não é nosso risco de reajuste.

A infraestrutura é **fixa por instalação**, não por cliente. Enquanto cada
cliente tinha a própria conta AWS — dakza, agenciabs7 — ela era um custo direto
de R$ 260 por cliente, e nenhum preço de mercado fecha com isso. Com o cadastro
self-service, os clientes novos entram todos na mesma instalação: a mesma R$ 260
se divide.

## O preço, com 60% de margem

Margem bruta de 60% significa preço = custo ÷ 0,40. Só que o custo por cliente
depende de quantos clientes dividem a instalação — então o preço não sai de uma
conta, sai de uma curva.

Custo de um cliente com 1.000 conversas, por tamanho da base:

| clientes | infra por cliente | custo | margem a R$ 197 | margem a R$ 147 |
|---|---|---|---|---|
| 1 | R$ 260 | R$ 290 | −47% | −97% |
| 2 | R$ 130 | R$ 160 | 19% | −9% |
| 3 | R$ 87 | R$ 117 | 41% | 21% |
| 5 | R$ 52 | R$ 82 | 58% | 44% |
| **6** | R$ 43 | R$ 73 | **63%** | 50% |
| 10 | R$ 26 | R$ 56 | **72%** | 62% |
| 20 | R$ 13 | R$ 43 | 78% | 71% |
| 30 | R$ 9 | R$ 39 | 80% | 74% |

**Preço de tabela: R$ 197 por número conectado, com 1.000 conversas inclusas.**

É o valor que cruza os 60% no **sexto cliente** e chega a 72% no décimo. A
R$ 147 a margem só alcança 60% com dez clientes — cedo demais para apertar.

**Ponto de equilíbrio: 2 clientes.** Cada cliente contribui R$ 167 acima do
próprio consumo, contra R$ 260 de instalação. Do segundo cliente em diante a
instalação se paga; a partir do sexto, com a margem pedida.

**Conversa adicional: R$ 0,10.** Custo R$ 0,03 — margem de 70%. É mais gorda de
propósito: quem estoura a franquia consome suporte junto.

### Por que cobrar por conversa e não por token

Porque **conversa a base conta e token não**. `conversations` existe e é
confiável; `cost_tokens` está zerado. Cobrar por conversa é a única cobrança que
pode ser emitida hoje, sem esperar o medidor.

E é melhor para o cliente: ele entende "mil atendimentos" e não entende "dois
milhões de tokens".

## O que ainda não está no preço

Sem estes, a margem de 60% é otimista:

- **suporte humano** — nenhuma hora está contabilizada;
- **S3 da mídia dos produtos** — centavos hoje, cresce com catálogo grande;
- **inadimplência** — o Asaas cobra por boleto emitido, pago ou não;
- **impostos sobre a receita** — 60% é margem bruta, não lucro.

## Antes de mudar o preço

1. Instalar o medidor de IA. Sem `ai_usage`, o custo continua modelado — e
   modelo erra na direção que ninguém percebe até a fatura.
2. Ler `cache_pct` no log depois de um dia de tráfego. Abaixo de ~50% em
   conversa movimentada, alguma coisa variável voltou para o prefixo.
3. Rever quando a base passar de 10 clientes: com a infra diluída, sobra
   espaço para baixar o preço e apertar a concorrência, ou para manter e
   engordar a margem.
