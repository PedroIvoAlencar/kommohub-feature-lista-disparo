# deploy/ — infraestrutura e pipeline do KommoHub v2

Terraform 1.15+, provider AWS 5.x, GitHub Actions com OIDC. A topologia é a da
§8 do `PLANO-V2.md`; os comentários no código explicam as decisões, este
documento explica a operação.

> **A produção não roda mais aqui.** Desde 03/10/2026 o KommoHub da zielhub
> roda no Coolify (`deploy/coolify/README.md`), e o deploy é push no branch +
> Redeploy manual. Os workflows `deploy-staging.yml` e `deploy-prod.yml` foram
> removidos em 27/10. Quando o CI ficou verde pela primeira vez, o de staging
> passou a disparar a cada merge na main e a tentar `terraform apply
> -auto-approve` numa AWS desligada. Ele falhava só porque o repositório não
> tem segredo da AWS; com a role configurada, criaria infraestrutura paga.
> Este documento e o Terraform ficam como referência. Para voltar à AWS,
> recupere os dois workflows do histórico (`git log --diff-filter=D --
> .github/workflows/`) e siga as seções abaixo.

```
deploy/
  terraform/
    bootstrap/          state, lock, ECR e as roles OIDC — roda uma vez
    modules/            módulos locais: network, security, alb, waf, ecs,
                        rds, redis, storage, monitoring, codedeploy, ecr
    environments/
      staging/          root de staging
      prod/             root de produção
  codedeploy/
    appspec.yaml        template do blue/green do serviço api
.github/workflows/
  ci.yml                lint, testes, validate e build — sem credencial AWS
```

---

## 1. O que é criado à mão, fora do Terraform

Três coisas. Todas por um motivo: dependem de decisão humana ou de validação
externa que um `apply` não pode resolver sozinho.

### 1.1 Domínio e zona no Route53

Registre o domínio (ou delegue a zona) e crie a hosted zone. Depois do primeiro
`terraform apply`, aponte os registros usando os outputs:

| Registro | Tipo | Alvo | Output |
|---|---|---|---|
| `api.<dominio>` | A (ALIAS) | ALB | `alb_dns_name` + `alb_zone_id` |
| `app.<dominio>` | A (ALIAS) | CloudFront | `cloudfront_domain_name` + `cloudfront_hosted_zone_id` |

Os registros ficam fora do Terraform porque a zona costuma ser compartilhada
com outros sistemas da agência — e um `destroy` acidental não deve levar junto
o DNS de tudo.

### 1.2 Certificados ACM

São **dois por ambiente**, e a região importa:

| Certificado | Região | Para | Variável |
|---|---|---|---|
| `api.<dominio>` | a mesma do ambiente (`sa-east-1`) | ALB | `alb_certificate_arn` |
| `app.<dominio>` | **us-east-1**, sempre | CloudFront | `cloudfront_certificate_arn` |

O CloudFront só aceita certificado em us-east-1; isso é uma regra do serviço,
não uma escolha. Valide por DNS e espere o status ficar `ISSUED` antes do
primeiro apply — o ALB não sobe com um certificado pendente.

```bash
aws acm request-certificate --region sa-east-1 \
  --domain-name api.kommohub.com.br --validation-method DNS

aws acm request-certificate --region us-east-1 \
  --domain-name app.kommohub.com.br --validation-method DNS
```

### 1.3 Role OIDC do GitHub Actions

O `bootstrap/` **cria** o provedor OIDC e as três roles. Ele está listado aqui
porque é a peça que costuma já existir na conta: **só pode haver um provedor
OIDC do GitHub por conta AWS**. Se outro projeto já criou o provedor, rode o
bootstrap com `create_github_oidc = false` e crie as roles à mão apontando para
o provedor existente, com estas condições de trust:

| Role | Condição de `sub` |
|---|---|
| deploy staging | `repo:<dono>/<repo>:ref:refs/heads/main` ou `repo:<dono>/<repo>:environment:staging` |
| deploy prod | `repo:<dono>/<repo>:environment:production` (StringEquals, exato) |
| plan | `repo:<dono>/<repo>:pull_request` |

A condição de prod é o que faz a aprovação valer: só um job que declara
`environment: production` recebe um token com esse subject, e o Environment do
GitHub exige os required reviewers antes de o job começar.

---

## 2. Bootstrap do state

Roda uma vez por conta AWS, com credenciais de administrador na máquina de
quem está fazendo o setup.

```bash
cd deploy/terraform/bootstrap

cp example.tfvars bootstrap.auto.tfvars
$EDITOR bootstrap.auto.tfvars        # troque 123456789012 pelo id da sua conta

terraform init
terraform apply
```

Cria:

- o **bucket de state** (versionado, cifrado, sem acesso público, negando
  tráfego sem TLS);
- a **tabela DynamoDB de lock** (`LockID`, sob demanda, com PITR);
- o **repositório ECR** compartilhado pelos dois ambientes, com lifecycle
  policy mantendo as últimas 20 imagens;
- o **provedor OIDC** do GitHub e as roles de staging, prod e plan.

Guarde os outputs — são eles que viram os secrets do GitHub:

```bash
terraform output
```

O state do bootstrap nasce local. Ou migre para o bucket recém-criado
(`terraform init -migrate-state` com um `backend.tf` apontando para
`bootstrap/terraform.tfstate`), ou guarde o arquivo num cofre. **Não versione
`terraform.tfstate` no git.**

> **Por que o ECR fica no bootstrap e não em cada ambiente.** Um repositório só,
> com tag por SHA do commit, é o que permite promover para produção exatamente
> a imagem que rodou em staging — verificável por digest. Com um repositório por
> ambiente, promover viraria copiar camadas entre registries e "o mesmo bit"
> deixaria de ser uma afirmação checável. A consequência é a ordem: bootstrap
> sempre primeiro.

---

## 3. Primeiro deploy de staging

### 3.1 Preencher as variáveis

```bash
cd deploy/terraform/environments/staging
cp example.tfvars staging.auto.tfvars
$EDITOR staging.auto.tfvars
```

O que **precisa** mudar (não há default):

- `alb_certificate_arn` — do certificado da §1.2, região do ambiente;
- `public_api_url` — `https://api.staging.<dominio>`;
- `media_bucket_name` e `frontend_bucket_name` — nome de bucket S3 é global,
  inclua o id da conta.

Vale revisar também `cloudfront_certificate_arn`, `cloudfront_aliases`,
`cors_origins` e `alarm_emails`.

### 3.2 Aplicar

```bash
terraform init -backend-config="bucket=kommohub-tfstate-<conta>"
terraform apply
```

O primeiro apply leva de 20 a 30 minutos — o RDS e o CloudFront são os lentos.

**Os serviços ECS vão subir com falha, e isso é esperado**: a task definition
aponta para `kommohub:bootstrap`, uma tag que ainda não existe. A ordem correta
é aplicar, publicar a primeira imagem e então rodar o deploy:

```bash
# ainda na raiz do repositório
aws ecr get-login-password --region sa-east-1 \
  | docker login --username AWS --password-stdin <conta>.dkr.ecr.sa-east-1.amazonaws.com

SHA=$(git rev-parse HEAD)
docker build --target runtime -t <conta>.dkr.ecr.sa-east-1.amazonaws.com/kommohub:$SHA .
docker push <conta>.dkr.ecr.sa-east-1.amazonaws.com/kommohub:$SHA

cd deploy/terraform/environments/staging
terraform apply -var="image_tag=$SHA"

aws ecs update-service --cluster kommohub-staging \
  --service kommohub-staging-api \
  --task-definition "$(terraform output -raw api_task_definition_arn)"

aws ecs update-service --cluster kommohub-staging \
  --service kommohub-staging-worker \
  --task-definition "$(terraform output -raw worker_task_definition_arn)"
```

Daqui em diante quem faz isso é o `deploy-staging.yml`.

### 3.3 Preencher o que o Terraform não preenche

A chave da OpenAI não nasce do Terraform. O segredo é criado com um
placeholder e o Terraform ignora mudanças de valor, então o comando abaixo é
seguro e não será desfeito no próximo apply:

```bash
aws secretsmanager put-secret-value \
  --secret-id "$(terraform output -raw openai_secret_name)" \
  --secret-string 'sk-...'
```

Depois, force um novo deploy para as tasks relerem o segredo:

```bash
aws ecs update-service --cluster kommohub-staging \
  --service kommohub-staging-api --force-new-deployment
```

### 3.4 Confirmar as inscrições dos alarmes

Cada endereço em `alarm_emails` recebe um e-mail do SNS. Enquanto ninguém
clicar no link de confirmação, a inscrição fica pendente e **nenhum alarme
chega a lugar nenhum**. É o passo mais fácil de esquecer.

### 3.5 Apontar o DNS

Com os outputs `alb_dns_name` / `alb_zone_id` e `cloudfront_domain_name` /
`cloudfront_hosted_zone_id`, crie os ALIAS descritos na §1.1.

---

## 4. Produção

Mesma sequência, com três diferenças:

1. `enable_blue_green = true`, o que liga o CodeDeploy, o listener de teste e o
   deployment group com rollback automático por alarme;
2. `rds_deletion_protection = true` e `force_destroy_buckets = false` — um
   `terraform destroy` em prod falha de propósito;
3. o deploy é sempre manual, pelo workflow **Deploy prod**, com a tag da imagem
   que já passou por staging.

```bash
cd deploy/terraform/environments/prod
cp example.tfvars prod.auto.tfvars
$EDITOR prod.auto.tfvars
terraform init -backend-config="bucket=kommohub-tfstate-<conta>"
terraform apply
```

---

## 5. Configuração do GitHub

### 5.1 Secrets do repositório

Nomes exatos, todos em **Settings → Secrets and variables → Actions →
Secrets**:

| Nome | Valor | Origem |
|---|---|---|
| `AWS_DEPLOY_ROLE_STAGING` | ARN da role de deploy de staging | `terraform output staging_deploy_role_arn` no bootstrap |
| `AWS_DEPLOY_ROLE_PROD` | ARN da role de deploy de prod | `terraform output prod_deploy_role_arn` no bootstrap |
| `TF_STATE_BUCKET` | nome do bucket de state | `terraform output state_bucket` no bootstrap |

Não há chave de acesso estática em lugar nenhum: as duas roles são assumidas
por OIDC, com token de vida curta, amarrado a este repositório.

### 5.2 Variáveis do repositório

Em **Settings → Secrets and variables → Actions → Variables**:

| Nome | Exemplo |
|---|---|
| `AWS_REGION` | `sa-east-1` |
| `ECR_REPOSITORY` | `kommohub` |

### 5.3 Environments

Crie dois Environments em **Settings → Environments**:

#### `staging`

Sem required reviewers. Variáveis do Environment:

| Nome | Exemplo |
|---|---|
| `ALB_CERTIFICATE_ARN` | `arn:aws:acm:sa-east-1:...:certificate/...` |
| `CLOUDFRONT_CERTIFICATE_ARN` | `arn:aws:acm:us-east-1:...:certificate/...` |
| `CLOUDFRONT_ALIASES` | `["app.staging.kommohub.com.br"]` |
| `PUBLIC_API_URL` | `https://api.staging.kommohub.com.br` |
| `PUBLIC_APP_URL` | `https://app.staging.kommohub.com.br` |
| `CORS_ORIGINS` | `["https://app.staging.kommohub.com.br"]` |
| `MEDIA_BUCKET_NAME` | `kommohub-staging-media-123456789012` |
| `FRONTEND_BUCKET_NAME` | `kommohub-staging-web-123456789012` |
| `ALARM_EMAILS` | `["devops@exemplo.com.br"]` |

As três últimas com colchetes são listas: o Terraform lê variáveis `TF_VAR_*`
como HCL/JSON, então o valor precisa ser JSON válido.

#### `production`

Com **required reviewers** — é isso que segura o deploy. Marque também
*"Prevent self-review"* se o time tiver mais de uma pessoa. As mesmas variáveis
acima, com os valores de produção.

> A trust policy da role de prod exige o subject
> `repo:<dono>/<repo>:environment:production`. Sem o Environment configurado, o
> `configure-aws-credentials` falha com `Not authorized to perform
> sts:AssumeRoleWithWebIdentity` — o que é o comportamento correto, não um bug.

### 5.4 Observação sobre `workflow_run`

O `deploy-staging.yml` dispara com `workflow_run` depois do CI. Workflows com
esse gatilho **só são lidos da branch padrão**: editar o arquivo num PR não
muda o comportamento até o merge em `main`.

---

## 6. O ciclo normal

```
PR aberto
  └─ ci.yml: go vet, golangci-lint, build, test -race (com Postgres e Redis
             reais), web (typecheck/lint/test/build), redocly lint,
             terraform fmt+validate nos três roots, docker build
             — nenhum job toca a AWS

merge na main
  └─ ci.yml de novo
      └─ deploy-staging.yml (automático)
          build+push ECR :<sha>
          terraform apply -var image_tag=<sha>
          update-service api e worker  →  wait services-stable
          smoke test em /healthz
          sync do SPA no S3 + invalidação do CloudFront

promoção
  └─ deploy-prod.yml (manual, Actions → Deploy prod → Run workflow)
      input: image_tag = o mesmo SHA que rodou em staging
      aprovação no Environment production
      confere que a imagem existe no ECR
      terraform plan (publicado no resumo do job) e apply
      worker primeiro (roda as migrations no boot)
      api em blue/green pelo CodeDeploy: canário de 10% por 5 minutos,
        observando os alarmes; qualquer um dispara → rollback automático
      smoke test, SPA, invalidação
```

**Rollback de produção**: rode o mesmo workflow com a tag anterior. Enquanto a
janela de `termination_wait_minutes` (15 min) não expirar, o task set antigo
ainda está de pé e o CodeDeploy consegue devolver o tráfego instantaneamente
pelo console.

---

## 7. Operação do dia a dia

```bash
# logs
aws logs tail /ecs/kommohub-prod/api --follow
aws logs tail /ecs/kommohub-prod/worker --follow

# shell numa task (staging: enable_execute_command = true por padrão)
aws ecs execute-command --cluster kommohub-staging \
  --task <task-id> --container api --interactive --command "/bin/sh"

# credenciais do banco
aws secretsmanager get-secret-value --secret-id kommohub-prod/database \
  --query SecretString --output text | jq -r .url

# estado dos alarmes
aws cloudwatch describe-alarms --alarm-name-prefix kommohub-prod \
  --query 'MetricAlarms[?StateValue!=`OK`].[AlarmName,StateValue,StateReason]' \
  --output table
```

Em produção `enable_execute_command` vem desligado: ECS Exec dá shell
interativo numa task que atende cliente. Ligue com um apply durante o
incidente e desligue depois — o apply deixa rastro, o acesso permanente não.

---

## 8. Coisas que a infraestrutura espera da aplicação

Três contratos que o Terraform não consegue garantir sozinho:

1. **`GET /healthz`** precisa responder 200 e ser barato. É o health check do
   target group e o critério do circuit breaker e do blue/green. Não coloque
   verificação de dependência externa nele — um Kommo fora do ar não deve
   derrubar as tasks.

2. **Métricas de fila**. O autoscaling do worker usa a métrica custom
   `KommoHub/Queue` → `QueueBacklogPerTask`, e o alarme usa `QueueDepth`, ambas
   com as dimensões `Environment` e `Service=worker`. **Quem publica é a
   aplicação**, não o Terraform: o worker consulta o `asynq.Inspector`, soma
   pending + scheduled + retry e chama `PutMetricData` (a permissão já está no
   task role). Enquanto isso não existir, o worker escala só por CPU e o alarme
   fica em `INSUFFICIENT_DATA` — que é o sinal visível de que falta o coletor.

3. **Heartbeat no SSE**. O `idle_timeout` do ALB está em 3600s por causa do
   endpoint `/accounts/{id}/events`, mas isso é o teto, não o mecanismo. O
   servidor deve mandar um comentário (`:\n\n`) a cada ~20s para atravessar
   proxies e detectar cliente morto.

---

## 9. Custo

Estimativa mensal, sem OpenAI, coerente com a §8 do plano:

| Item | staging | prod |
|---|---|---|
| RDS t4g.medium | ~60 (single-AZ) | ~120 (Multi-AZ) |
| ElastiCache t4g.small | ~25 (sem réplica) | ~50 (com réplica) |
| Fargate | ~60 (com Spot no worker) | ~95 |
| ALB | 20 | 20 |
| NAT Gateway | 35 (um) | 70 (um por AZ) |
| S3 + CloudFront + ECR + CloudWatch | ~15 | ~25 |
| **Total** | **~215** | **~380** |

Onde cortar em staging, se necessário: `redis_replica_count` já está em 0,
`worker_capacity_provider` já é Spot; o próximo passo seria
`enable_interface_endpoints = true` e derrubar o NAT, trocando ~35 USD de NAT
por ~7 USD por endpoint por AZ (compensa a partir de uns cinco endpoints só se
o volume de tráfego for baixo — vale medir).

---

## 10. Decisões que valem revisão

Estão comentadas no código, mas ficam listadas aqui porque são as que um
segundo par de olhos deveria contestar:

- **Diretórios em vez de workspaces.** O plano fala em workspaces; aqui são
  dois roots. State separado por prefixo torna impossível aplicar em prod
  achando que se está em staging, e permite que o blue/green exista só em um
  dos ambientes sem `count` espalhado pelo código.

- **AOF do Redis não existe.** A §8 do plano pede "AOF ligado", mas o
  ElastiCache não suporta AOF desde o Redis 2.8.22. A durabilidade aqui vem de
  réplica Multi-AZ com failover automático e snapshot diário. Aceitável porque
  a fonte da verdade é o Postgres — mas é uma diferença real em relação ao
  plano escrito.

- **`maxmemory-policy = noeviction`.** O Redis carrega as filas do asynq;
  `volatile-lru` descartaria jobs agendados em silêncio sob pressão de memória.
  Com `noeviction`, a escrita falha de forma visível. Em compensação, encher a
  memória vira erro de aplicação — daí o alarme em 75%.

- **Autoscaling do api por `ALBRequestCountPerTarget`.** Uma conexão SSE conta
  como uma requisição e ocupa a task por horas: a métrica subestima a carga do
  inbox. A política de CPU cobre o buraco, mas o limiar de 3000 req/task/min
  precisa ser recalibrado com dado real (questão 3 da §13 do plano).

- **Retenção de log.** 14 dias em staging, 90 em prod. Acima disso, exportar
  para o S3 sai mais barato que pagar retenção no CloudWatch.

- **`AdministratorAccess` nas roles de deploy.** O que segura o risco é a
  condição de trust (este repositório, este branch, este environment, token de
  vida curta), não a policy. Restringir vale quando a topologia estabilizar.

- **`.terraform.lock.hcl` está no `.gitignore` da raiz.** Deveria ser
  versionado: é ele que garante que o CI e a máquina do dev resolvam o mesmo
  provider. Vale corrigir junto com a fase 0.
