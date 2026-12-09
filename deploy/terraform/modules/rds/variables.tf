variable "name_prefix" {
  description = "Prefixo dos nomes (identifier, subnet group, parameter group, segredo)."
  type        = string
}

variable "vpc_id" {
  description = "VPC onde o banco vive."
  type        = string
}

variable "private_subnet_ids" {
  description = "Subnets privadas do subnet group. Precisa de pelo menos duas AZs para Multi-AZ."
  type        = list(string)
}

variable "allowed_security_group_ids" {
  description = "Security groups autorizados a abrir conexão na 5432. Só o SG das tasks do ECS entra aqui — nada de CIDR aberto."
  type        = list(string)
}

variable "engine_version" {
  description = "Versão do PostgreSQL. Informe só a major para acompanhar as minor automaticamente."
  type        = string
  default     = "16"
}

variable "parameter_group_family" {
  description = "Família do parameter group, casada com a engine_version."
  type        = string
  default     = "postgres16"
}

variable "instance_class" {
  description = "Classe da instância. §8 do plano: db.t4g.medium (2 vCPU, 4 GB) como ponto de partida."
  type        = string
  default     = "db.t4g.medium"
}

variable "allocated_storage" {
  description = "Storage inicial em GB."
  type        = number
  default     = 50
}

variable "max_allocated_storage" {
  description = "Teto do storage autoscaling. Zero desliga o crescimento automático."
  type        = number
  default     = 300
}

variable "multi_az" {
  description = "Standby síncrono em outra AZ. true em prod (a perda do banco para o atendimento de todos os clientes), false em staging."
  type        = bool
  default     = false
}

variable "database_name" {
  description = "Nome do banco criado no boot."
  type        = string
  default     = "kommohub"
}

variable "master_username" {
  description = "Usuário administrador. A aplicação deve usar um usuário próprio, com menos poder, criado nas migrations."
  type        = string
  default     = "kommohub"
}

variable "backup_retention_days" {
  description = "Dias de backup automático. É isso que habilita o PITR — a janela de restauração point-in-time é igual à retenção."
  type        = number
  default     = 7

  validation {
    condition     = var.backup_retention_days >= 1 && var.backup_retention_days <= 35
    error_message = "Retenção precisa ficar entre 1 e 35 dias; 0 desligaria o PITR."
  }
}

variable "backup_window" {
  description = "Janela UTC do backup. 06:00-07:00 UTC = 03:00-04:00 em São Paulo, fora do horário comercial."
  type        = string
  default     = "06:00-07:00"
}

variable "maintenance_window" {
  description = "Janela UTC de manutenção, depois do backup."
  type        = string
  default     = "sun:07:30-sun:08:30"
}

variable "performance_insights_retention_days" {
  description = "Retenção do Performance Insights. 7 dias é gratuito; 731 é pago."
  type        = number
  default     = 7
}

variable "monitoring_interval" {
  description = "Intervalo do Enhanced Monitoring em segundos (0, 1, 5, 10, 15, 30, 60). 0 desliga."
  type        = number
  default     = 60
}

variable "deletion_protection" {
  description = "Impede a exclusão da instância. Ligado em prod."
  type        = bool
  default     = false
}

variable "skip_final_snapshot" {
  description = "Pula o snapshot final ao destruir. true só em staging."
  type        = bool
  default     = true
}

variable "apply_immediately" {
  description = "Aplica mudanças fora da janela de manutenção. true em staging para iterar rápido; false em prod."
  type        = bool
  default     = false
}

variable "kms_key_arn" {
  description = "CMK para storage, Performance Insights e o segredo da senha."
  type        = string
}

variable "secret_recovery_window_in_days" {
  description = "Janela de recuperação do segredo da senha."
  type        = number
  default     = 7
}

variable "max_connections" {
  description = <<-EOT
    Teto de conexões do Postgres.

    A t4g.medium tem 4 GB, e o default do RDS (LEAST({DBInstanceClassMemory/9531392}, 5000))
    dá ~450. O pool do pgx nas tasks precisa caber aqui com folga:
    (tasks de api + tasks de worker) x pool_size < max_connections.
    O alarme de conexões da §10 do plano dispara em 80% deste valor.
  EOT
  type        = number
  default     = 400
}

variable "log_min_duration_ms" {
  description = "Loga queries acima deste tempo. -1 desliga. 500ms pega o que vale investigar sem afogar o log."
  type        = number
  default     = 500
}
