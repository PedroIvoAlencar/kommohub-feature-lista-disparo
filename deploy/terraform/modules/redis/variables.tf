variable "name_prefix" {
  description = "Prefixo dos nomes. O replication group id aceita no máximo 40 caracteres."
  type        = string
}

variable "vpc_id" {
  description = "VPC onde o cluster vive."
  type        = string
}

variable "private_subnet_ids" {
  description = "Subnets privadas do subnet group."
  type        = list(string)
}

variable "allowed_security_group_ids" {
  description = "Security groups autorizados na porta 6379. Só as tasks do ECS."
  type        = list(string)
}

variable "engine_version" {
  description = "Versão do Redis."
  type        = string
  default     = "7.1"
}

variable "parameter_group_family" {
  description = "Família do parameter group, casada com a engine_version."
  type        = string
  default     = "redis7"
}

variable "node_type" {
  description = "Tipo do nó. §8 do plano: cache.t4g.small (2 vCPU burstable, 1,37 GB)."
  type        = string
  default     = "cache.t4g.small"
}

variable "replica_count" {
  description = "Réplicas além do primário. 0 em staging; 1 em prod, o que habilita failover automático e Multi-AZ."
  type        = number
  default     = 0

  validation {
    condition     = var.replica_count >= 0 && var.replica_count <= 5
    error_message = "replica_count precisa ficar entre 0 e 5."
  }
}

variable "snapshot_retention_days" {
  description = <<-EOT
    Dias de retenção dos snapshots diários.

    Atenção: o plano fala em "AOF ligado", mas o ElastiCache não suporta AOF
    desde o Redis 2.8.22 — não existe o parâmetro. A durabilidade aqui vem de
    (a) réplica em outra AZ com failover automático e (b) snapshot diário.
    Para o KommoHub isso é suficiente: o Redis guarda fila, locks, debounce,
    rate limit e cache. A fonte da verdade é o Postgres; perder o Redis custa
    reprocessar jobs em voo, não dados de cliente. Os jobs de cadência e digest
    são reconstruíveis a partir de `enrollments` e `digest_config`.
  EOT
  type        = number
  default     = 1
}

variable "snapshot_window" {
  description = "Janela UTC do snapshot diário."
  type        = string
  default     = "05:00-06:00"
}

variable "maintenance_window" {
  description = "Janela UTC de manutenção."
  type        = string
  default     = "sun:08:30-sun:09:30"
}

variable "kms_key_arn" {
  description = "CMK para criptografia em repouso e para o segredo do auth token."
  type        = string
}

variable "auth_token_enabled" {
  description = "Liga o AUTH do Redis. Exige transit encryption; o token vai para o Secrets Manager."
  type        = bool
  default     = true
}

variable "maxmemory_policy" {
  description = <<-EOT
    Política de despejo quando a memória enche.

    noeviction de propósito: o Redis aqui não é só cache — carrega as filas do
    asynq (§4.2 do plano). Com volatile-lru o Redis descartaria silenciosamente
    jobs agendados sob pressão de memória, e uma cadência de follow-up sumiria
    sem erro nenhum. Com noeviction a escrita falha de forma visível, o job
    volta com retry e o alarme de memória dispara.
  EOT
  type        = string
  default     = "noeviction"
}

variable "apply_immediately" {
  description = "Aplica mudanças fora da janela de manutenção."
  type        = bool
  default     = false
}

variable "log_retention_days" {
  description = "Retenção dos log groups de slow-log e engine-log."
  type        = number
  default     = 30
}

variable "secret_recovery_window_in_days" {
  description = "Janela de recuperação do segredo do auth token."
  type        = number
  default     = 7
}
