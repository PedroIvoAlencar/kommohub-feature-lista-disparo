variable "name_prefix" {
  description = "Prefixo do nome do Web ACL e das métricas."
  type        = string
}

variable "alb_arn" {
  description = "ARN do ALB ao qual o Web ACL será associado."
  type        = string
}

variable "rate_limit_per_5min" {
  description = <<-EOT
    Requisições por IP em janela de 5 minutos antes do bloqueio.

    Não confunda com o rate limit de aplicação (§9 do plano), que é por conta e
    por rota cara e vive no Redis. Este aqui é a rede de proteção grosseira
    contra scraping e força bruta — precisa ser folgado o bastante para não
    pegar um escritório inteiro atrás de um NAT.
  EOT
  type        = number
  default     = 10000
}

variable "count_only_rules" {
  description = <<-EOT
    Regras gerenciadas colocadas em modo COUNT em vez de BLOCK.

    Os webhooks do Kommo e do uazapi mandam corpos JSON grandes e às vezes
    caracteres que o CommonRuleSet interpreta como injeção. Comece com
    SizeRestrictions_BODY em count, olhe os logs do WAF e só então promova.
  EOT
  type        = list(string)
  default     = ["SizeRestrictions_BODY"]
}

variable "enable_logging" {
  description = "Manda os eventos do WAF para um log group do CloudWatch. Sem isso não dá para calibrar as regras."
  type        = bool
  default     = true
}

variable "log_retention_days" {
  description = "Retenção do log group do WAF."
  type        = number
  default     = 30
}
