# O que outra stack, um runbook ou o pipeline de CI/CD precisa saber daqui.

output "aws_region" {
  description = "Região deste ambiente."
  value       = var.aws_region
}

output "name_prefix" {
  description = "Prefixo aplicado a todos os recursos."
  value       = local.name_prefix
}

# ------------------------------------------------------------------ deploy

output "ecr_repository_url" {
  description = "Destino do `docker push` no CI. Repositório compartilhado, criado no bootstrap."
  value       = data.aws_ecr_repository.app.repository_url
}

output "ecs_cluster_name" {
  description = "Cluster ECS — entrada do `aws ecs update-service`."
  value       = module.ecs.cluster_name
}

output "ecs_api_service_name" {
  description = "Serviço api."
  value       = module.ecs.api_service_name
}

output "ecs_worker_service_name" {
  description = "Serviço worker."
  value       = module.ecs.worker_service_name
}

output "api_task_definition_family" {
  description = "Família da task definition do api — o CI baixa a revisão atual e registra uma nova com a imagem nova."
  value       = module.ecs.api_task_definition_family
}

output "worker_task_definition_family" {
  description = "Família da task definition do worker."
  value       = module.ecs.worker_task_definition_family
}

output "api_task_definition_arn" {
  description = "Revisão do api registrada neste apply. O pipeline aponta o serviço (ou o CodeDeploy) para ela."
  value       = module.ecs.api_task_definition_arn
}

output "worker_task_definition_arn" {
  description = "Revisão do worker registrada neste apply."
  value       = module.ecs.worker_task_definition_arn
}

output "codedeploy_application_name" {
  description = "Aplicação CodeDeploy do api, ou vazio quando o blue/green está desligado."
  value       = var.enable_blue_green ? module.codedeploy[0].application_name : ""
}

output "codedeploy_deployment_group_name" {
  description = "Deployment group do api, ou vazio."
  value       = var.enable_blue_green ? module.codedeploy[0].deployment_group_name : ""
}

# ------------------------------------------------------------------ frontend

output "frontend_bucket_name" {
  description = "Destino do `aws s3 sync` do bundle do SPA."
  value       = module.storage.frontend_bucket_name
}

output "cloudfront_distribution_id" {
  description = "Distribuição a invalidar depois do sync."
  value       = module.storage.cloudfront_distribution_id
}

output "cloudfront_domain_name" {
  description = "Domínio do CloudFront. Alvo do ALIAS de app. no Route53."
  value       = module.storage.cloudfront_domain_name
}

output "cloudfront_hosted_zone_id" {
  description = "Hosted zone do CloudFront, para o registro ALIAS."
  value       = module.storage.cloudfront_hosted_zone_id
}

# ------------------------------------------------------------------ rede

output "alb_dns_name" {
  description = "DNS do ALB. Alvo do ALIAS de api. no Route53."
  value       = module.alb.dns_name
}

output "alb_zone_id" {
  description = "Hosted zone do ALB, para o registro ALIAS."
  value       = module.alb.zone_id
}

output "vpc_id" {
  description = "VPC do ambiente."
  value       = module.network.vpc_id
}

output "private_subnet_ids" {
  description = "Subnets privadas — necessárias para rodar uma task avulsa de migração ou de backfill."
  value       = module.network.private_subnet_ids
}

output "ecs_tasks_security_group_id" {
  description = "Security group das tasks. Use o mesmo ao rodar uma task avulsa, senão ela não alcança o banco."
  value       = module.ecs.security_group_id
}

output "nat_gateway_public_ips" {
  description = "IPs de saída. É o que se manda para o uazapi ou o Kommo liberar em allowlist."
  value       = module.network.nat_gateway_public_ips
}

# ------------------------------------------------------------------ dados

output "rds_endpoint" {
  description = "Endpoint do PostgreSQL."
  value       = module.rds.endpoint
}

output "rds_secret_arn" {
  description = "Segredo com as credenciais do banco. O valor nunca sai daqui."
  value       = module.rds.secret_arn
}

output "redis_primary_endpoint" {
  description = "Endpoint de escrita do Redis."
  value       = module.redis.primary_endpoint
}

output "media_bucket_name" {
  description = "Bucket de mídia."
  value       = module.storage.media_bucket_name
}

# ------------------------------------------------------------------ segurança

output "tenant_kms_key_alias" {
  description = "Alias da CMK de envelope encryption dos segredos de tenant."
  value       = module.security.tenant_key_alias
}

output "openai_secret_name" {
  description = "Segredo cujo valor precisa ser preenchido fora do Terraform depois do primeiro apply."
  value       = "${local.name_prefix}/openai-api-key"
}

# ------------------------------------------------------------------ operação

output "alarms_topic_arn" {
  description = "Tópico SNS que recebe todos os alarmes."
  value       = module.monitoring.sns_topic_arn
}

output "alarm_names" {
  description = "Inventário dos alarmes criados."
  value       = module.monitoring.alarm_names
}

output "log_groups" {
  description = "Log groups das tasks."
  value = {
    api    = module.ecs.api_log_group_name
    worker = module.ecs.worker_log_group_name
  }
}
