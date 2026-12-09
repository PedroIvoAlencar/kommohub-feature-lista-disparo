# Root de PRODUÇÃO. A composição é literalmente a mesma de
# environments/staging — os módulos são os mesmos, na mesma ordem. O que muda
# são os valores em example.tfvars: um NAT por AZ, RDS Multi-AZ com proteção de
# exclusão, Redis com réplica, blue/green via CodeDeploy, retenção maior.
#
# Se um recurso existir aqui e não em staging, a topologia deixou de ser
# testável antes de produção. Resista à tentação.

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project     = var.project
      Environment = var.environment
      ManagedBy   = "terraform"
    }
  }
}

locals {
  name_prefix = "${var.project}-${var.environment}"
}

# ================================================================== base

module "network" {
  source = "../../modules/network"

  name_prefix                = local.name_prefix
  cidr_block                 = var.vpc_cidr
  availability_zones         = var.availability_zones
  single_nat_gateway         = var.single_nat_gateway
  enable_flow_logs           = var.enable_flow_logs
  enable_interface_endpoints = var.enable_interface_endpoints
  flow_logs_retention_days   = var.log_retention_days
}

module "security" {
  source = "../../modules/security"

  name_prefix = local.name_prefix

  # 30 dias de janela para desistir de destruir uma CMK, e 30 dias para
  # recuperar um segredo apagado. Em produção, o custo de esperar é sempre
  # menor que o custo de não conseguir voltar atrás.
  kms_deletion_window_in_days    = 30
  secret_recovery_window_in_days = 30
}

# O repositório de imagens é compartilhado entre os ambientes e criado em
# deploy/terraform/bootstrap — ver o comentário longo lá sobre promoção por
# digest. Aqui só o referenciamos.
data "aws_ecr_repository" "app" {
  name = var.ecr_repository_name
}

module "storage" {
  source = "../../modules/storage"

  name_prefix           = local.name_prefix
  media_bucket_name     = var.media_bucket_name
  frontend_bucket_name  = var.frontend_bucket_name
  kms_key_arn           = module.security.data_key_arn
  media_expiration_days = var.media_expiration_days
  media_cors_origins    = var.cors_origins
  force_destroy         = var.force_destroy_buckets

  cloudfront_aliases         = var.cloudfront_aliases
  cloudfront_certificate_arn = var.cloudfront_certificate_arn
  cloudfront_price_class     = var.cloudfront_price_class
}

# ================================================================== dados

module "rds" {
  source = "../../modules/rds"

  name_prefix        = local.name_prefix
  vpc_id             = module.network.vpc_id
  private_subnet_ids = module.network.private_subnet_ids

  # Vazio de propósito: a regra que libera o ECS é criada em
  # security_groups.tf, no root. Ver a explicação lá.
  allowed_security_group_ids = []

  instance_class        = var.rds_instance_class
  multi_az              = var.rds_multi_az
  allocated_storage     = var.rds_allocated_storage
  backup_retention_days = var.rds_backup_retention_days
  max_connections       = var.rds_max_connections
  deletion_protection   = var.rds_deletion_protection
  skip_final_snapshot   = var.rds_skip_final_snapshot
  apply_immediately     = var.rds_apply_immediately

  kms_key_arn                    = module.security.data_key_arn
  secret_recovery_window_in_days = 30
}

module "redis" {
  source = "../../modules/redis"

  name_prefix                = local.name_prefix
  vpc_id                     = module.network.vpc_id
  private_subnet_ids         = module.network.private_subnet_ids
  allowed_security_group_ids = []

  node_type               = var.redis_node_type
  replica_count           = var.redis_replica_count
  snapshot_retention_days = var.redis_snapshot_retention_days
  apply_immediately       = var.rds_apply_immediately
  log_retention_days      = var.log_retention_days

  kms_key_arn                    = module.security.data_key_arn
  secret_recovery_window_in_days = 30
}

# ================================================================== entrada

module "alb" {
  source = "../../modules/alb"

  name_prefix       = local.name_prefix
  vpc_id            = module.network.vpc_id
  public_subnet_ids = module.network.public_subnet_ids

  certificate_arn     = var.alb_certificate_arn
  ingress_cidr_blocks = var.alb_ingress_cidr_blocks
  idle_timeout        = var.alb_idle_timeout
  enable_blue_green   = var.enable_blue_green

  enable_deletion_protection = true
}

module "waf" {
  source = "../../modules/waf"

  name_prefix         = local.name_prefix
  alb_arn             = module.alb.arn
  rate_limit_per_5min = var.waf_rate_limit_per_5min
  log_retention_days  = var.log_retention_days
}

# ================================================================== aplicação

module "ecs" {
  source = "../../modules/ecs"

  name_prefix = local.name_prefix
  environment = var.environment

  vpc_id                = module.network.vpc_id
  private_subnet_ids    = module.network.private_subnet_ids
  alb_security_group_id = module.alb.security_group_id
  target_group_arn      = module.alb.blue_target_group_arn
  alb_resource_label    = module.alb.autoscaling_resource_label

  image = "${data.aws_ecr_repository.app.repository_url}:${var.image_tag}"

  api_cpu               = var.api_cpu
  api_memory            = var.api_memory
  api_desired_count     = var.api_desired_count
  api_min_capacity      = var.api_min_capacity
  api_max_capacity      = var.api_max_capacity
  api_capacity_provider = var.api_capacity_provider

  worker_cpu               = var.worker_cpu
  worker_memory            = var.worker_memory
  worker_desired_count     = var.worker_desired_count
  worker_min_capacity      = var.worker_min_capacity
  worker_max_capacity      = var.worker_max_capacity
  worker_capacity_provider = var.worker_capacity_provider

  api_requests_per_target     = var.api_requests_per_target
  worker_queue_backlog_target = var.worker_queue_backlog_target

  deployment_controller  = var.enable_blue_green ? "CODE_DEPLOY" : "ECS"
  enable_execute_command = var.enable_execute_command
  log_retention_days     = var.log_retention_days
  container_insights     = var.container_insights

  tenant_kms_key_arn = module.security.tenant_key_arn
  data_kms_key_arn   = module.security.data_key_arn
  media_bucket_arn   = module.storage.media_bucket_arn

  environment_variables = {
    LOG_LEVEL       = var.log_level
    PUBLIC_API_URL  = var.public_api_url
    CORS_ORIGINS    = join(",", var.cors_origins)
    OPENAI_BASE_URL = "https://api.openai.com/v1"
    S3_MEDIA_BUCKET = module.storage.media_bucket_name

    # O go-redis precisa saber que a conexão é TLS (transit encryption ligado).
    REDIS_ADDR = module.redis.addr
    REDIS_TLS  = "true"
    REDIS_DB   = "0"

    JWT_ACCESS_TTL  = "15m"
    JWT_REFRESH_TTL = "168h"
  }

  # O ECS resolve estes ARNs na hora de subir a task e injeta como variável de
  # ambiente. O valor nunca aparece na task definition, no console nem no state.
  secret_references = {
    DATABASE_URL   = module.rds.database_url_secret_ref
    REDIS_URL      = module.redis.redis_url_secret_ref
    JWT_SECRET     = module.security.jwt_secret_arn
    MASTER_KEY     = module.security.master_key_secret_arn
    OPENAI_API_KEY = module.security.openai_secret_arn
  }

  secret_arns = concat(
    module.security.secret_arns,
    [module.rds.secret_arn, module.redis.secret_arn],
  )
}

# ================================================================== observabilidade

module "monitoring" {
  source = "../../modules/monitoring"

  name_prefix = local.name_prefix
  environment = var.environment

  alarm_emails = var.alarm_emails

  alb_arn_suffix          = module.alb.arn_suffix
  target_group_arn_suffix = module.alb.blue_target_group_arn_suffix
  ecs_cluster_name        = module.ecs.cluster_name
  api_service_name        = module.ecs.api_service_name
  worker_service_name     = module.ecs.worker_service_name

  rds_identifier      = module.rds.identifier
  rds_max_connections = module.rds.max_connections

  redis_replication_group_id = module.redis.replication_group_id

  http_5xx_threshold    = var.http_5xx_threshold
  queue_depth_threshold = var.queue_depth_threshold
}

# ================================================================== deploy

module "codedeploy" {
  source = "../../modules/codedeploy"
  count  = var.enable_blue_green ? 1 : 0

  name_prefix      = local.name_prefix
  ecs_cluster_name = module.ecs.cluster_name
  ecs_service_name = module.ecs.api_service_name

  prod_listener_arns = [module.alb.https_listener_arn]
  test_listener_arns = [module.alb.test_listener_arn]

  blue_target_group_name  = module.alb.blue_target_group_name
  green_target_group_name = module.alb.green_target_group_name

  alarm_names = module.monitoring.rollback_alarm_names
}
