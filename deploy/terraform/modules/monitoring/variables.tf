variable "name_prefix" {
  description = "Prefixo dos nomes de tópico, alarmes e dashboard."
  type        = string
}

variable "environment" {
  description = "Ambiente — entra como dimensão nas métricas custom da aplicação."
  type        = string
}

variable "alarm_emails" {
  description = "E-mails inscritos no tópico de alarme. Cada inscrição precisa ser confirmada por link, uma vez, manualmente."
  type        = list(string)
  default     = []
}

variable "sns_kms_key_id" {
  description = <<-EOT
    CMK do tópico SNS. Vazio deixa sem criptografia em repouso.

    Cuidado: NÃO use alias/aws/sns aqui. A chave gerenciada da AWS não permite
    que o CloudWatch publique no tópico, e os alarmes falham em silêncio — a
    régua muda de estado e ninguém recebe nada. Criptografar exige uma CMK com
    key policy liberando cloudwatch.amazonaws.com em kms:GenerateDataKey*.
  EOT
  type        = string
  default     = ""
}

# ------------------------------------------------------------------ alvos

variable "alb_arn_suffix" {
  description = "Sufixo do ARN do ALB (dimensão LoadBalancer)."
  type        = string
}

variable "target_group_arn_suffix" {
  description = "Sufixo do ARN do target group do api (dimensão TargetGroup)."
  type        = string
}

variable "ecs_cluster_name" {
  description = "Nome do cluster ECS."
  type        = string
}

variable "api_service_name" {
  description = "Nome do serviço api."
  type        = string
}

variable "worker_service_name" {
  description = "Nome do serviço worker."
  type        = string
}

variable "rds_identifier" {
  description = "Identificador da instância RDS."
  type        = string
}

variable "rds_max_connections" {
  description = "Teto de conexões configurado no parameter group. O alarme dispara numa fração dele."
  type        = number
}

variable "redis_replication_group_id" {
  description = "ID do replication group do Redis."
  type        = string
}

variable "queue_metric_namespace" {
  description = "Namespace das métricas publicadas pela aplicação."
  type        = string
  default     = "KommoHub/Queue"
}

variable "queue_depth_metric_name" {
  description = "Métrica de profundidade absoluta da fila publicada pelo worker. Ver o comentário em modules/ecs/autoscaling.tf."
  type        = string
  default     = "QueueDepth"
}

# ------------------------------------------------------------------ limiares

variable "http_5xx_threshold" {
  description = "Respostas 5xx do backend numa janela de 5 minutos antes de alarmar. Um SSE que cai não gera 5xx; o que aparece aqui é erro de verdade."
  type        = number
  default     = 25
}

variable "target_p95_latency_seconds" {
  description = "p95 de latência do ALB. Endpoints de IA são assíncronos, então o request HTTP deveria ser rápido."
  type        = number
  default     = 2
}

variable "queue_depth_threshold" {
  description = "Profundidade de fila que caracteriza acúmulo. Combinado com o período longo, distingue pico normal de consumo travado."
  type        = number
  default     = 500
}

variable "queue_depth_evaluation_periods" {
  description = "Períodos de 5 minutos com a fila acima do limiar antes de alarmar. 3 = 15 minutos crescendo sem escoar."
  type        = number
  default     = 3
}

variable "rds_connections_threshold_ratio" {
  description = "Fração de max_connections que dispara o alarme de saturação."
  type        = number
  default     = 0.8

  validation {
    condition     = var.rds_connections_threshold_ratio > 0 && var.rds_connections_threshold_ratio < 1
    error_message = "A fração precisa ficar entre 0 e 1."
  }
}

variable "rds_cpu_threshold" {
  description = "CPU média do RDS, em porcento."
  type        = number
  default     = 80
}

variable "rds_free_storage_bytes" {
  description = "Piso de espaço livre no RDS. 10 GB dá tempo de reagir antes de o autoscaling de storage ser acionado ou falhar."
  type        = number
  default     = 10737418240
}

variable "redis_memory_threshold" {
  description = "Uso de memória do Redis em porcento. Com maxmemory-policy noeviction, encher significa erro de escrita e job perdido."
  type        = number
  default     = 75
}

variable "ecs_cpu_threshold" {
  description = "CPU do serviço, em porcento, acima da qual há algo errado mesmo com autoscaling."
  type        = number
  default     = 85
}

variable "create_dashboard" {
  description = "Cria um dashboard do CloudWatch com o painel operacional básico."
  type        = bool
  default     = true
}
