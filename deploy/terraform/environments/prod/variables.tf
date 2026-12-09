# ================================================================== identidade

variable "aws_region" {
  description = "Região da AWS. sa-east-1 (São Paulo) mantém dados pessoais no Brasil e corta a latência até o Kommo e o uazapi."
  type        = string
  default     = "sa-east-1"
}

variable "project" {
  description = "Nome do projeto. Entra na tag Project e no prefixo de todos os recursos."
  type        = string
  default     = "kommohub"
}

variable "environment" {
  description = "Nome do ambiente. Entra na tag Environment, no prefixo dos recursos e na dimensão das métricas custom."
  type        = string
  default     = "prod"
}

# ================================================================== rede

variable "vpc_cidr" {
  description = "CIDR da VPC. Faixas distintas por ambiente permitem peering futuro sem colisão."
  type        = string
  default     = "10.30.0.0/16"
}

variable "availability_zones" {
  description = "AZs usadas. Duas, conforme a §8 do plano."
  type        = list(string)
  default     = ["sa-east-1a", "sa-east-1c"]
}

variable "single_nat_gateway" {
  description = "Um NAT só para toda a VPC. Em prod deve ser false: um NAT por AZ elimina o ponto único de falha da saída para OpenAI, Kommo e uazapi."
  type        = bool
  default     = false
}

variable "enable_flow_logs" {
  description = "VPC Flow Logs de tráfego rejeitado."
  type        = bool
  default     = true
}

variable "enable_interface_endpoints" {
  description = "VPC endpoints de interface para ECR, Logs, Secrets Manager e KMS."
  type        = bool
  default     = false
}

# ================================================================== domínio e TLS

variable "alb_certificate_arn" {
  description = "Certificado ACM da MESMA região, para api.<domínio>. Criado fora do Terraform — ver deploy/README.md."
  type        = string
}

variable "cloudfront_certificate_arn" {
  description = "Certificado ACM em us-east-1, para app.<domínio>. Vazio usa o certificado padrão do CloudFront."
  type        = string
  default     = ""
}

variable "cloudfront_aliases" {
  description = "Domínios servidos pelo CloudFront. Precisa estar coberto pelo certificado acima."
  type        = list(string)
  default     = []
}

variable "cloudfront_price_class" {
  description = "Classe de preço do CloudFront."
  type        = string
  default     = "PriceClass_All"
}

variable "public_api_url" {
  description = "URL pública da API. Usada para montar as URLs de webhook mostradas no painel (§2.11 do plano)."
  type        = string
}

variable "cors_origins" {
  description = "Origens autorizadas no CORS da API — a URL do SPA."
  type        = list(string)
  default     = []
}

variable "alb_ingress_cidr_blocks" {
  description = "De onde o ALB aceita tráfego. O painel é público, então 0.0.0.0/0; quem filtra abuso é o WAF."
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "alb_idle_timeout" {
  description = "Timeout de conexão ociosa do ALB. Alto por causa do SSE — ver o comentário em modules/alb/variables.tf."
  type        = number
  default     = 3600
}

variable "waf_rate_limit_per_5min" {
  description = "Limite de requisições por IP em 5 minutos no WAF."
  type        = number
  default     = 10000
}

# ================================================================== imagem

variable "ecr_repository_name" {
  description = "Repositório ECR compartilhado, criado pelo bootstrap. Um só para api, worker e migrate."
  type        = string
  default     = "kommohub"
}

variable "image_tag" {
  description = <<-EOT
    Tag da imagem que as task definitions apontam.

    O ciclo normal é: o CI faz push de <sha> e chama `update-service`, e o
    Terraform ignora mudanças em task_definition (ver modules/ecs). Este valor
    só importa no primeiro apply e quando alguém precisa fixar uma versão
    específica na infraestrutura.
  EOT
  type        = string
  default     = "bootstrap"
}

# ================================================================== armazenamento

variable "media_bucket_name" {
  description = "Bucket de mídia. Nome de bucket é global — inclua o id da conta."
  type        = string
}

variable "frontend_bucket_name" {
  description = "Bucket do SPA. Nome global também."
  type        = string
}

variable "force_destroy_buckets" {
  description = "Permite destruir buckets com conteúdo. Sempre false em prod — é a última barreira contra apagar mídia de cliente."
  type        = bool
  default     = false
}

variable "media_expiration_days" {
  description = "Teto de retenção de mídia no S3. Precisa ser >= a maior retenção LGPD contratada."
  type        = number
  default     = 400
}

# ================================================================== ECS

variable "api_cpu" {
  description = "CPU do api em unidades ECS (512 = 0,5 vCPU)."
  type        = number
  default     = 512
}

variable "api_memory" {
  description = "Memória do api em MiB."
  type        = number
  default     = 1024
}

variable "api_desired_count" {
  description = "Tasks do api."
  type        = number
  default     = 2
}

variable "api_min_capacity" {
  description = "Piso do autoscaling do api."
  type        = number
  default     = 2
}

variable "api_max_capacity" {
  description = "Teto do autoscaling do api."
  type        = number
  default     = 8
}

variable "worker_cpu" {
  description = "CPU do worker (1024 = 1 vCPU)."
  type        = number
  default     = 1024
}

variable "worker_memory" {
  description = "Memória do worker em MiB."
  type        = number
  default     = 2048
}

variable "worker_desired_count" {
  description = "Tasks do worker."
  type        = number
  default     = 2
}

variable "worker_min_capacity" {
  description = "Piso do autoscaling do worker. Nunca 0: o scheduler do asynq precisa de alguém vivo."
  type        = number
  default     = 2
}

variable "worker_max_capacity" {
  description = "Teto do autoscaling do worker."
  type        = number
  default     = 10
}

variable "api_capacity_provider" {
  description = "FARGATE ou FARGATE_SPOT para o api."
  type        = string
  default     = "FARGATE"
}

variable "worker_capacity_provider" {
  description = "FARGATE ou FARGATE_SPOT para o worker."
  type        = string
  default     = "FARGATE"
}

variable "worker_queue_backlog_target" {
  description = "Jobs pendentes por task do worker antes de escalar."
  type        = number
  default     = 30
}

variable "api_requests_per_target" {
  description = "Requisições por task por minuto antes de escalar o api."
  type        = number
  default     = 3000
}

variable "enable_execute_command" {
  description = "Habilita `aws ecs execute-command` nas tasks."
  type        = bool
  default     = false
}

variable "enable_blue_green" {
  description = "Usa CodeDeploy blue/green no serviço api, com rollback automático por alarme (§8 do plano)."
  type        = bool
  default     = true
}

# ================================================================== dados

variable "rds_instance_class" {
  description = "Classe da instância RDS."
  type        = string
  default     = "db.t4g.medium"
}

variable "rds_multi_az" {
  description = "Standby síncrono em outra AZ."
  type        = bool
  default     = true
}

variable "rds_allocated_storage" {
  description = "Storage inicial do RDS em GB."
  type        = number
  default     = 50
}

variable "rds_backup_retention_days" {
  description = "Dias de backup automático — é o que define a janela de PITR."
  type        = number
  default     = 7
}

variable "rds_max_connections" {
  description = "Teto de conexões do Postgres."
  type        = number
  default     = 400
}

variable "rds_deletion_protection" {
  description = "Impede a exclusão da instância."
  type        = bool
  default     = true
}

variable "rds_skip_final_snapshot" {
  description = "Pula o snapshot final ao destruir."
  type        = bool
  default     = false
}

variable "rds_apply_immediately" {
  description = "Aplica mudanças fora da janela de manutenção."
  type        = bool
  default     = false
}

variable "redis_node_type" {
  description = "Tipo do nó do ElastiCache."
  type        = string
  default     = "cache.t4g.small"
}

variable "redis_replica_count" {
  description = "Réplicas do Redis. 1 em prod: é o que habilita failover automático e Multi-AZ."
  type        = number
  default     = 1
}

variable "redis_snapshot_retention_days" {
  description = "Retenção dos snapshots do Redis."
  type        = number
  default     = 7
}

# ================================================================== observabilidade

variable "log_retention_days" {
  description = "Retenção dos log groups das tasks."
  type        = number
  default     = 90
}

variable "alarm_emails" {
  description = "E-mails inscritos no tópico SNS de alarmes. Cada um confirma a inscrição por link, uma vez."
  type        = list(string)
  default     = []
}

variable "http_5xx_threshold" {
  description = "5xx numa janela de 5 minutos antes de alarmar."
  type        = number
  default     = 25
}

variable "queue_depth_threshold" {
  description = "Profundidade de fila que caracteriza acúmulo."
  type        = number
  default     = 500
}

variable "container_insights" {
  description = "enabled | enhanced | disabled no cluster ECS."
  type        = string
  default     = "enabled"
}

variable "log_level" {
  description = "Nível do slog da aplicação. info em prod — debug em produção vira custo de ingestão e ruído."
  type        = string
  default     = "info"
}
