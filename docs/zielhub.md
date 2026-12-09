# Branch `zielhub` — o KommoHub vendido como SaaS

Esta branch existe para uma coisa que a linha principal não faz: **vender o
produto**. O `fase-1-nucleo` atende a operação da agência, onde cada conta é
cadastrada à mão por quem já conhece o cliente. Aqui o produto precisa se
sustentar sozinho — cobrar, limitar, e deixar entrar quem a gente nunca viu.

Nasceu de `fase-1-nucleo` em 17/08/2026, no commit `4ae6d65`.

## O que já existe do lado da infraestrutura

A pilha da zielhub está no ar, montada com os mesmos scripts de `deploy/economico`:

| | |
|---|---|
| Conta AWS | `667558012838`, região `sa-east-1` |
| Domínio | `https://kommohub.zielhub.com` (ACM validado por DNS, redirect do 80) |
| Banco | RDS `kommohub`, db.t4g.micro, schema v1 aplicado |
| Serviços | `kommohub-api` e `kommohub-web` no cluster `kommohub` |
| Relógio | regra `kommohub-tick` a cada 5 minutos |

A conta sobe **vazia**: sem cliente, sem credencial de Kommo, uazapi ou OpenAI.
O primeiro super admin foi criado pelo `primeiro-acesso.sh`, com a senha em
`/kommohub/admin/senha` no SSM.

Atenção a um detalhe dessa conta: ela **hospeda também o `hermes-dev`**, com
cluster, RDS e ALB próprios. Nada do KommoHub encosta neles — os nomes são todos
distintos —, mas quem for mexer em infraestrutura ali precisa saber que não está
sozinho.

## Por onde começa o trabalho

[plano-cobranca.md](plano-cobranca.md) é o plano do modelo atual — cliente
pagante como super admin, cobrança por instância e por replicação. Comece por
ele: a §1 mostra um bloqueio que decide a arquitetura antes de qualquer código.

[prompt-monetizacao.md](prompt-monetizacao.md) é o documento que guia a
implementação: fases, critério de aceite e as decisões que já estão tomadas.
A §13 do [registro de decisões](decisoes.md) explica por que o gateway é o Asaas
e por que a cobrança é avulsa em vez de assinatura.

A primeira fase não escreve código de produto: mede o custo real por conta no
`ai_usage` de produção. O markup e o teto de consumo de cada plano saem dessa
medição, e não de estimativa.

## O que diverge daqui para frente

O que muda nesta branch é o que um SaaS tem e uma ferramenta interna não precisa:
cobrança e limites com consequência, entrada self-service, e a marca. O núcleo —
ingestão, agente, automações, cadências — continua vindo da linha principal.

Vale trazer `fase-1-nucleo` para cá com frequência, e não o contrário: conserto
de motor nasce lá, onde há cliente real gerando o defeito.
