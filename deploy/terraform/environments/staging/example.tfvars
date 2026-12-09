# Copie para staging.auto.tfvars e ajuste. Nenhum valor sensível aqui —
# senhas, chaves e tokens vivem no Secrets Manager (ver modules/security).
#
#   cp example.tfvars staging.auto.tfvars
#
# O .gitignore da raiz ignora *.tfvars e abre exceção só para example.tfvars.

aws_region  = "sa-east-1"
project     = "kommohub"
environment = "staging"

# ---------------------------------------------------------------- rede
# 10.20.x em staging, 10.30.x em prod: faixas distintas para que um peering
# futuro entre os dois (para backfill, por exemplo) não colida.
vpc_cidr           = "10.20.0.0/16"
availability_zones = ["sa-east-1a", "sa-east-1c"]

# Um NAT só. Se ele cair, staging fica sem saída para OpenAI e Kommo — em
# staging isso é um incômodo, não um incidente.
single_nat_gateway = true

enable_flow_logs           = false
enable_interface_endpoints = false

# ---------------------------------------------------------------- domínio
# Certificados e zona DNS são criados FORA do Terraform (deploy/README.md).
# O da região é para o ALB; o de us-east-1, para o CloudFront.
alb_certificate_arn        = "arn:aws:acm:sa-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000"
cloudfront_certificate_arn = "arn:aws:acm:us-east-1:123456789012:certificate/11111111-1111-1111-1111-111111111111"
cloudfront_aliases         = ["app.staging.kommohub.com.br"]
cloudfront_price_class     = "PriceClass_100"

public_api_url = "https://api.staging.kommohub.com.br"
cors_origins   = ["https://app.staging.kommohub.com.br"]

# Vale restringir aos IPs do escritório enquanto staging não tiver cliente.
alb_ingress_cidr_blocks = ["0.0.0.0/0"]

# 3600s por causa do SSE do inbox. Ver modules/alb/variables.tf.
alb_idle_timeout = 3600

waf_rate_limit_per_5min = 10000

# ---------------------------------------------------------------- imagem
# Repositório compartilhado com prod, criado pelo bootstrap.
ecr_repository_name = "kommohub"

# Só importa no primeiro apply; depois quem move a imagem é o pipeline.
image_tag = "bootstrap"

# ---------------------------------------------------------------- storage
# Nome de bucket S3 é global: troque pelo id da sua conta.
media_bucket_name    = "kommohub-staging-media-123456789012"
frontend_bucket_name = "kommohub-staging-web-123456789012"

force_destroy_buckets = true
media_expiration_days = 120

# ---------------------------------------------------------------- ECS
# Mesmo dimensionamento de prod por task (0,5 vCPU / 1 GB no api, 1 vCPU / 2 GB
# no worker), com teto de autoscaling menor. Manter o tamanho da task igual é o
# que faz um teste de carga em staging significar alguma coisa.
api_cpu           = 512
api_memory        = 1024
api_desired_count = 2
api_min_capacity  = 1
api_max_capacity  = 4

worker_cpu           = 1024
worker_memory        = 2048
worker_desired_count = 2
worker_min_capacity  = 1
worker_max_capacity  = 4

# Spot no worker: job do asynq tem retry, então uma task reciclada custa
# reprocessamento, não perda. No api, Spot derrubaria conexões SSE sem motivo.
api_capacity_provider    = "FARGATE"
worker_capacity_provider = "FARGATE_SPOT"

api_requests_per_target     = 3000
worker_queue_backlog_target = 30

enable_execute_command = true
enable_blue_green      = false

# ---------------------------------------------------------------- dados
rds_instance_class        = "db.t4g.medium"
rds_multi_az              = false
rds_allocated_storage     = 20
rds_backup_retention_days = 7
rds_max_connections       = 200
rds_deletion_protection   = false
rds_skip_final_snapshot   = true
rds_apply_immediately     = true

redis_node_type               = "cache.t4g.small"
redis_replica_count           = 0
redis_snapshot_retention_days = 1

# ---------------------------------------------------------------- observabilidade
log_retention_days = 14

# Cada endereço recebe um e-mail de confirmação do SNS. Sem clicar no link, a
# inscrição fica pendente e o alarme não chega a ninguém.
alarm_emails = ["devops@exemplo.com.br"]

# Mais frouxo que prod: staging quebra por definição.
http_5xx_threshold    = 50
queue_depth_threshold = 500

container_insights = "enabled"
