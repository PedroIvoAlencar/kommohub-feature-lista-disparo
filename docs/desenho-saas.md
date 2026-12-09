# Desenho — como o self-service vai funcionar

Versão navegável, com os diagramas desenhados:
https://claude.ai/code/artifact/3837be48-ebab-43df-9a09-2bedb0898b24

Hoje cada cliente é uma instalação inteira da AWS, montada à mão. Este desenho
troca isso por uma instalação só, com uma cerca dentro do banco — e uma porta que
o cliente abre sozinho.

## O que já existe, conferido no código

| | |
|---|---|
| existe | `Claims` do JWT carrega `OrgID` e `IsSuperAdmin`; o login já emite os dois |
| existe | domínio de acesso e de contas usam `OrgID` em 14 arquivos |
| falta | não há tabela `orgs` nas 32 de produção; `users` e `accounts` não têm `org_id` |
| falta | `paraUsuarioV1` devolve `OrgID: uuid.Nil` — todos leem um campo que ninguém preenche |
| falta | não há rota nem tela de cadastro (`web/src/routes/` só tem `login.tsx`) |
| falta | não há serviço de e-mail no projeto; o freio de tentativas mora no Redis, ausente na pilha econômica |

Daí a conclusão que orienta o resto: **não é preciso inventar multi-tenancy, é
preciso ligar o que já está desenhado.**

## Figura 1 — a cerca que não existe

Hoje `accounts` é raiz, sem dono:

```
        super admin  (is_super_admin = true)
              │
              └── enxerga e administra TODAS
                  ┌────────┬────────┬────────┐
                  conta A  conta B  conta C
```

O guarda de acesso confirma: para super admin, o servidor confere apenas que **a
conta existe** — não que ela é dele. Enquanto cada cliente tem sua própria AWS,
isso nunca incomodou. Num SaaS, cada pagante administraria os clientes dos
outros.

Depois:

```
                 ZielHub  (org raiz — a plataforma)
                     │
        ┌────────────┴────────────┐
  ┌ org Alfa ─────────┐    ┌ org Beta ─────────┐
  │ admin (users)     │    │ admin (users)     │
  │ conta A, conta B  │    │ conta C           │
  └───────────────────┘    └───────────────────┘
```

Duas colunas novas e uma tabela nova. "Super admin" deixa de significar "vê a
instalação" e passa a significar "administra a própria organização".

## Figura 2 — como a cerca é aplicada em cada request

1. **navegador** — manda o access token, que já carrega `org` nos claims
2. **middleware** — valida e extrai `OrgID` (hoje chega zerado)
3. **InTenantTx** — `SET LOCAL app.org_id` antes da primeira consulta, no mesmo
   lugar onde o escopo por conta já é fixado
4. **handler** — roda a consulta com o filtro de sempre. É a camada que erra
5. **postgres · RLS** — a policy descarta o resto. Com o passo 4 errado o
   resultado é **zero linhas**, nunca o dado do concorrente

O passo 5 é o que sobra quando o passo 4 falha. Sem ele, a separação depende de
revisar uma centena de handlers e nunca mais errar — e já achamos três lugares
nesta base onde um `WHERE` faltando passou meses despercebido.

**Aceite:** remover de propósito o filtro do Go de uma consulta e o resultado
continuar vazio. Se ainda voltar dado, a cerca não está de pé.

## Figura 3 — a porta: do anúncio à primeira conversa

1. **Chega pela LP.** O botão "Pedir acesso" vira "Criar conta" — e essa troca é
   a última tarefa de todas, porque antes dela levaria a uma tela que não termina
   em nada.
2. **Preenche nome, empresa, e-mail e senha.** Numa transação: cria a org, cria o
   usuário como admin dela, abre a assinatura em trial. E-mail repetido não
   revela que já existe.
3. **Entra direto no painel, com uma conta de demonstração pronta** — modo solo,
   prompt de exemplo, um produto no catálogo. Dá para conversar com o agente
   *antes* de ter Kommo, número ou chave da OpenAI.
4. **Confirma o e-mail.** Só então liberam as ações que geram custo: conectar
   Kommo e conectar número. Ler o painel, não.
5. **Conecta o Kommo e lê o QR.** Meta: do cadastro ao QR em menos de três
   minutos, sem instrução nenhuma.
6. **Escreve o prompt e vê o agente atender.** Daqui o medidor começa a contar.

Duas dependências travam pedaços disto, e nenhuma é código: o passo 4 precisa de
serviço de e-mail (não existe nenhum no projeto) e o freio contra robô precisa do
Redis (a pilha econômica não tem). Dá para lançar em beta fechado por convite
antes de resolver as duas.

## Figura 4 — o medidor, e o que ele ainda não mede

| dimensão | fonte hoje | dá para faturar? |
|---|---|---|
| instâncias | `whatsapp_instances`, uma linha por número | quase — falta a foto diária, senão o cliente desconecta na véspera e não paga o mês |
| replicação | nada; `ReplicateConfig` roda e não deixa registro | não — é preciso primeiro gravar que aconteceu |
| consumo de IA | uma linha de log e um inteiro por conversa | não — ver abaixo |

### O consumo de IA não é mensurável hoje

O [plano de cobrança](plano-cobranca.md) mandava medir o custo real no `ai_usage`
de produção. **Essa tabela não existe** — está só nas migrations da v2, que estão
dormentes. O próprio código admite, em `jobs_ia.go`: o uso vai para o log porque
é "a contabilidade mínima até a tabela `ai_usage` entrar".

O que produção guarda é `conversations.cost_tokens`, um inteiro por conversa. Sem
modelo, sem separar entrada de saída, sem data por chamada. E a consulta que soma
isso já traz o aviso no comentário: não há custo em centavos nem quebra por
modelo.

**Um inteiro de tokens não vira dinheiro.** Token de entrada do gpt-4o e token de
saída de um o-series diferem por mais de uma ordem de grandeza no preço. Somar os
dois num campo só perde exatamente a informação que faz a conta fechar.

Isso **inverte a ordem do plano**: o medidor precisa ser instalado antes de
medir. A fase 0 não é uma consulta na base atual — é ligar a gravação e esperar
um ciclo.

A parte boa: o domínio já tem o tipo certo. `agent.Uso` carrega `TokensEntrada`,
`TokensSaida` e `Modelo` — os três campos necessários, calculados a cada turno e
jogados fora num `log.InfoContext`. Gravar em vez de logar é uma tabela nova e
uma chamada.

## Figura 5 — o ciclo de vida do cliente

```
cadastro ──▶ trial ──▶ ativo ──▶ vencido
   │           │         │          │
   │           │         │          └ bloqueia escrita, continua deixando ler
   │           │         └ limites do plano barram o excesso com frase útil
   │           └ conecta, configura, atende; medidor conta desde já
   └ e-mail não confirmado: lê o painel, não conecta nada
```

A regra que atravessa todas as transições: **nunca apagar dado nem desconectar
número em silêncio.** Quem parou de pagar precisa poder voltar e encontrar a
operação onde deixou.

Falta uma peça que não é de cobrança: **o aviso de quando a IA para**. Já
aconteceu — tudo configurado, o agente mudo, e a causa (chave sem crédito) só
existia no CloudWatch. Numa operação nossa é um chamado; num cliente
self-service é um cancelamento silencioso. A saída é ligar as falhas de crédito e
chave inválida ao evento `budget_exceeded`, que já existe na matriz de
notificações e hoje não tem nada por trás.

## Ordem de construção

A cerca primeiro, sempre. Abrir a porta de um terreno sem divisa é o único erro
deste projeto que não tem conserto depois, porque envolve dado de cliente que já
entrou.

1. **Cerca** — `orgs`, `org_id`, escopo em toda leitura, RLS · 3 a 4 dias
2. **Porta** — contrato, criação de org, freio, tela · 2 dias
3. **Primeira conversa** — conta de demonstração e assistente guiado · 2 dias
4. **Medidor** — gravação de uso de IA, foto diária, trilha de replicação
5. **Fatura** — fechamento idempotente por org e competência, Asaas
6. **O botão da LP** — 5 minutos, e é o último

Cerca de oito a nove dias de código. A medição de consumo corre em paralelo, mas
só produz preço depois de um mês de dados reais.

O detalhamento tarefa a tarefa está em [tarefas-cadastro.md](tarefas-cadastro.md).
