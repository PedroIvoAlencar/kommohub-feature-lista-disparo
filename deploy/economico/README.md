# deploy/economico — a pilha enxuta

O `deploy/terraform/` descreve a topologia **projetada** (VPC própria, NAT, WAF,
worker, Redis, CloudFront, blue/green): ~380 USD/mês em produção. Este diretório
é outra coisa: a réplica **do que roda hoje**, montada para custar o mínimo.

Foi usada para subir a conta `421946397331` em 11/08/2026.

A instalação da zielhub (conta `667558012838`) saiu desta pilha em 03/10/2026 e roda no servidor próprio: ver [`deploy/coolify`](../coolify/README.md). Os scripts daqui não servem mais para ela.

## O que sobe

```
internet → ALB (HTTP :80)
             ├── /api/*  → serviço api  (Fargate 0.25 vCPU / 0.5 GB)
             └── /*      → serviço web  (nginx com o dist do painel)
                                ↓
                          RDS postgres db.t4g.micro (privado)
```

Segredos no **SSM Parameter Store** (SecureString, sem custo), lidos pelo ECS na
subida do contêiner — nunca ficam na task definition.

## As escolhas que barateiam

| Escolha | Por quê | Economia |
|---|---|---|
| VPC **default**, tasks com IP público | Sem NAT Gateway. O que protege é o security group: a task só aceita tráfego do ALB. | ~35 USD/mês por AZ |
| **Sem Redis** | A aplicação já roda sem fila — tempo real e rate limit se desligam sozinhos, com aviso no log. | ~25 USD/mês |
| **Sem CloudFront** | O painel é estático servido pelo nginx, atrás do mesmo ALB. | ~5–15 USD/mês |
| RDS **t4g.micro single-AZ** | Elegível ao free tier. Multi-AZ dobra o preço. | ~15–60 USD/mês |
| **SSM** em vez de Secrets Manager | SecureString é de graça. | 0,40 USD por segredo |
| Log com retenção de **14 dias** | 90 dias só se justifica com incidente para investigar. | pouco, mas soma |

Estimativa: **~40–60 USD/mês**, e menos ainda enquanto o free tier cobrir o RDS.
O ALB (~18 USD) é o maior item fixo.

## Ordem

```bash
cd deploy/economico
./subir.sh        # rede, segredos, banco, ECR, IAM, ALB, cluster
./publicar.sh     # compila e publica api, tick, varredura, migrador e web no ECR
./schema.sh       # aplica docs/schema-producao-v1.sql (task dentro da VPC)
./servicos.sh     # task definitions + serviços api e web
./migrar.sh aplicar   # leva o schema da base antiga até o de produção de hoje
```

## Migrations: `migrar.sh` e `implantar.sh`

O schema de produção muda por **migrations** em `internal/migrador/sql/`
(`NNN-nome.sql`), embutidas no binário `migrador`. Cada banco guarda em
`migracoes_aplicadas` o que já rodou nele — é isso que responde "qual DDL
entrou em qual instalação", pergunta que antes não tinha resposta.

```bash
./migrar.sh status     # o que rodou e o que falta neste banco (não muda nada)
./migrar.sh aplicar    # aplica as pendentes, em ordem
./implantar.sh         # publicar → migrar → trocar as tasks → conferir digest e /healthz
```

- A task do migrador nasce da task definition da **API da própria instalação**
  (mesma rede, mesmo papel, só o segredo do banco) — serve à pilha enxuta e à
  da agência sem nome fixo de parâmetro. `PERFIL`, `CLUSTER` e `SERVICO_API`
  escolhem a instalação; `MOSTRAR_TD=1` imprime a task sem registrar nada.
- Cada migration roda na sua transação, **junto com o registro**: ou as duas
  entram, ou nenhuma. Falhou, para — e as tasks da API não são trocadas.
- `lock_timeout` de 5 s: um `ALTER TABLE` numa tabela ocupada desiste e tenta
  de novo em vez de ficar na fila travando as consultas da API atrás dele.
- Migration aplicada **não se edita**: o checksum muda e o migrador para.
  Mudou de ideia? Migration nova.


Todos são idempotentes: repetir não duplica recurso.

## Deploy simultâneo (vários clientes)

Cada cliente vive numa conta AWS própria. `clientes.conf` é a lista — uma linha
por instalação, com o perfil do AWS CLI, a região, o domínio e os nomes de
cluster, serviço, repositório e tag. `frota.sh` lê essa lista e trabalha em
todas as contas em paralelo.

```bash
./frota.sh status                    # quem está no ar, com que digest
./frota.sh publicar --aplicar        # compila UMA vez, publica em cada conta
./frota.sh deploy                    # ENSAIO: mostra as migrations pendentes de cada conta
./frota.sh deploy   --aplicar        # aplica as migrations, troca as tasks e espera estabilizar
./frota.sh tudo     --aplicar        # publicar + deploy
```

Ele **pergunta em quais contas trabalhar**:

```
== clientes em clientes.conf ==
   1) dakza          conta 421946397331   kommohub.dakza.cloud
   2) agenciabs7     conta 573025756608   app.agenciabs7.com.br

Quais contas? números separados por vírgula (ex.: 1,3), 'todos', ou Enter para sair.
> 1,2
```

O número da conta AWS aparece do lado do nome porque é ele que diz de qual
cliente se trata — nome é apelido, conta é identidade.

Para pular a pergunta: `--so dakza,agenciabs7` ou `--todos`. Sem terminal
(cron, outro script) ele segue com todos sem travar esperando resposta.

**Sem `--aplicar` é ensaio**: imprime o plano e não muda nada. O padrão é esse
porque a lista inclui produção de cliente — ver o plano antes é o que impede o
deploy certo na conta errada. E `deploy --aplicar` ainda repete em voz alta
quais clientes vai mexer e espera um `sim` digitado.

Nenhuma linha da tabela usa o perfil `default`, de propósito: ele muda de conta
conforme o que se está fazendo no dia. Cada cliente tem um perfil com o nome
dele em `~/.aws/config`.

O binário é compilado **uma vez** e a mesma imagem vai para o ECR de cada conta,
então o digest é idêntico em toda a frota. O `deploy` lê o digest publicado
**antes** de trocar e o compara com o que ficou rodando: é a defesa contra o
push que falha em silêncio e passa por deploy bem-sucedido (já aconteceu aqui).
Depois confere `/api/healthz` no domínio.

Um cliente que falha não derruba os outros — cada um tem seu código de saída, e
o resumo final diz quantos falharam. Perfil ausente, serviço com nome errado ou
tag inexistente no ECR param **antes** de qualquer troca.

## Duas armadilhas que custaram tempo

**`MASTER_KEY` precisa decodificar para exatamente 32 bytes** (AES-256). Um
`openssl rand -base64 48` gera 48 e a API morre no boot com a mensagem certa —
o correto é `-base64 32`.

**`SCHEMA_BANCO=producao`**, não `v1`. Os valores válidos são `producao` (as 29
tabelas que já existem) e `alvo` (as migrations da v2). Com qualquer outro
valor a aplicação fala com o schema da v2 e o login quebra com
`column "org_id" does not exist` — sobe, responde `/healthz`, e só falha quando
alguém tenta entrar.

## O que ainda falta (decisão humana)

1. **Domínio, DNS e HTTPS.** O domínio desta instalação é
   **kommohub.dakza.cloud**, e o DNS do `dakza.cloud` fica na **Hostinger**
   (`ns1/ns2.dns-parking.com`), não no Route53 — então os registros são criados
   lá, à mão. São dois:

   | Nome | Tipo | Valor |
   |---|---|---|
   | `kommohub` | CNAME | `kommohub-424015617.sa-east-1.elb.amazonaws.com` |
   | `_11e64e8f6a66a83abdda507b69617dab.kommohub` | CNAME | `_b63d46fce4357c6f87d5551680b2482e.jkddzztszm.acm-validations.aws.` |

   O segundo é a validação do certificado ACM (`sa-east-1`), e **precisa
   continuar existindo** — a AWS o relê para renovar o certificado todo ano.

   Com os dois no ar: `./https.sh kommohub.dakza.cloud` espera o certificado
   ficar ISSUED, cria o listener 443 e transforma o 80 em redirect 301.

   `PUBLIC_API_URL` já está em `https://kommohub.dakza.cloud/api` na task
   definition — é dela que saem as URLs de webhook registradas no Kommo e no
   uazapi. O painel chama a API por caminho relativo (`/api`), então trocar de
   domínio não exige rebuild do front.

2. ~~**Primeiro acesso ao painel.**~~ Resolvido por `cmd/primeiroacesso`, que
   grava o super admin inicial direto no banco (a criação de logins pelo painel
   exige um super admin, e não há rota pública de registro — de propósito).

   ```bash
   ./primeiro-acesso.sh alandepaulajr@gmail.com Alan
   # a senha é gerada e guardada cifrada em /kommohub/admin/senha
   aws ssm get-parameter --region sa-east-1 --name /kommohub/admin/senha \
     --with-decryption --query Parameter.Value --output text
   ```

   Rodar de novo com o mesmo e-mail **troca a senha** — é também a saída para
   "perdi o acesso". Para revogar um login de bootstrap depois que o definitivo
   está de pé, rode o comando com `REMOVER=<email>` e sem `EMAIL`; ele recusa
   apagar o ÚLTIMO super admin, senão ninguém mais entraria no painel.

   Acesso atual desta instalação: **admin@akza.com**.

3. **Credenciais por conta** (Kommo, uazapi, OpenAI): cadastradas pelo painel,
   cifradas com `SECRETS_KEY_V1`. **Essa chave não pode mudar depois** — trocá-la
   torna ilegível tudo que já foi cifrado.

4. **O tick.** A imagem `:tick` está publicada, mas não há agendamento. Na
   produção atual ele roda como task agendada do EventBridge.
