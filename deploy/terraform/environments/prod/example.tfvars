# Copie para prod.auto.tfvars e ajuste. Nenhum valor sensível aqui — senhas,
# chaves e tokens vivem no Secrets Manager (ver modules/security).
#
#   cp example.tfvars prod.auto.tfvars
#
# O .gitignore da raiz ignora *.tfvars e abre exceção só para example.tfvars.

aws_region  = "sa-east-1"
project     = "kommohub"
environment = "prod"

# ---------------------------------------------------------------- rede
# 10.30.x em prod, 10.20.x em staging: faixas distintas para permitir peering
# durante a migração conta a conta da §12 do plano.
vpc_cidr           = "10.30.0.0/16"
availability_zones = ["sa-east-1a", "sa-east-1c"]

# Um NAT por AZ. Custa ~35 USD/mês a mais, e é o que impede que a queda de uma
# AZ deixe metade das tasks sem alcançar a OpenAI e o Kommo.
single_nat_gateway = false

enable_flow_logs = true

# VPC endpoints de interface custam ~7 USD/mês cada por AZ. Ligue quando o
# tráfego de ECR e CloudWatch pelo NAT justificar — vale medir antes.
enable_interface_endpoints = false

# ---------------------------------------------------------------- domínio
# Certificados e zona DNS são criados FORA do Terraform (deploy/README.md).
alb_certificate_arn        = "arn:aws:acm:sa-east-1:123456789012:certificate/22222222-2222-2222-2222-222222222222"
cloudfront_certificate_arn = "arn:aws:acm:us-east-1:123456789012:certificate/33333333-3333-3333-3333-333333333333"
cloudfront_aliases         = ["app.kommohub.com.br"]

# PriceClass_All inclui os PoPs da América do Sul — é onde estão os usuários.
cloudfront_price_class = "PriceClass_All"

public_api_url = "https://api.kommohub.com.br"
cors_origins   = ["https://app.kommohub.com.br"]

alb_ingress_cidr_blocks = ["0.0.0.0/0"]

# 3600s por causa do SSE do inbox. Ver modules/alb/variables.tf.
alb_idle_timeout = 3600

# Folgado: um cliente grande atrás de um NAT corporativo pode gerar muita
# requisição legítima. Aperte só depois de olhar os logs do WAF.
waf_rate_limit_per_5min = 20000

# ---------------------------------------------------------------- imagem
# Repositório compartilhado com staging, criado pelo bootstrap. Promover para
# prod é apontar para a MESMA tag que passou em staging.
ecr_repository_name = "kommohub"

image_tag = "bootstrap"

# ---------------------------------------------------------------- storage
media_bucket_name    = "kommohub-prod-media-123456789012"
frontend_bucket_name = "kommohub-prod-web-123456789012"

force_destroy_buckets = false

# Precisa ser >= a maior retenção LGPD contratada (§2.11: 90/180/365 ou
# "manter tudo"). Com "manter tudo" vendido a algum cliente, este número tem
# que subir — senão o S3 apaga o que o produto prometeu guardar.
media_expiration_days = 400

# ---------------------------------------------------------------- ECS
# Tamanho de task conforme a §8 do plano. O teto de autoscaling é o que precisa
# de revisão assim que houver dado real de volume (questão 3 da §13).
api_cpu           = 512
api_memory        = 1024
api_desired_count = 2
api_min_capacity  = 2
api_max_capacity  = 8

worker_cpu           = 1024
worker_memory        = 2048
worker_desired_count = 2
worker_min_capacity  = 2
worker_max_capacity  = 10

# Nada de Spot em prod: uma task reciclada no meio de um turno de IA custa
# retry e latência para o lead do outro lado da conversa.
api_capacity_provider    = "FARGATE"
worker_capacity_provider = "FARGATE"

api_requests_per_target     = 3000
worker_queue_backlog_target = 30

# Desligado por padrão. Ligue durante um incidente, com apply, e desligue
# depois — ECS Exec dá acesso interativo à task de produção.
enable_execute_command = false

enable_blue_green = true

# ---------------------------------------------------------------- dados
rds_instance_class = "db.t4g.medium"

# Multi-AZ: a §8 do plano é explícita — perder o banco significa parar o
# atendimento de todos os clientes ao mesmo tempo.
rds_multi_az              = true
rds_allocated_storage     = 50
rds_backup_retention_days = 7
rds_max_connections       = 400
rds_deletion_protection   = true
rds_skip_final_snapshot   = false
rds_apply_immediately     = false

redis_node_type = "cache.t4g.small"

# Uma réplica em outra AZ: é isto que liga failover automático e Multi-AZ.
redis_replica_count           = 1
redis_snapshot_retention_days = 7

# ---------------------------------------------------------------- observabilidade
# 90 dias dá lastro para investigar um incidente que só apareceu no fechamento
# do mês. Acima disso, exporte para o S3 em vez de pagar retenção no CloudWatch.
log_retention_days = 90

alarm_emails = ["devops@exemplo.com.br", "plantao@exemplo.com.br"]

# Mais apertado que staging. 25 respostas 5xx em 5 minutos já é cliente vendo
# erro — e é o mesmo alarme que aborta um deploy blue/green ruim.
http_5xx_threshold    = 25
queue_depth_threshold = 500

container_insights = "enabled"

log_level = "info"
