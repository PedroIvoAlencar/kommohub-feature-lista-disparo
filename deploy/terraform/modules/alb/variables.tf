variable "name_prefix" {
  description = "Prefixo dos nomes. Cuidado: nome de ALB e de target group tem limite de 32 caracteres."
  type        = string

  validation {
    condition     = length(var.name_prefix) <= 22
    error_message = "name_prefix precisa ter no máximo 22 caracteres — os sufixos -api-green somam 10."
  }
}

variable "vpc_id" {
  description = "VPC onde ficam o ALB e os target groups."
  type        = string
}

variable "public_subnet_ids" {
  description = "Subnets públicas (uma por AZ) onde o ALB recebe interfaces."
  type        = list(string)
}

variable "certificate_arn" {
  description = "ARN do certificado ACM na MESMA região do ALB. Criado fora do Terraform — ver deploy/README.md."
  type        = string
}

variable "extra_certificate_arns" {
  description = "Certificados adicionais anexados ao listener HTTPS (SNI). Útil quando api. e app. têm certificados separados."
  type        = list(string)
  default     = []
}

variable "container_port" {
  description = "Porta em que o container do api escuta."
  type        = number
  default     = 8080
}

variable "health_check_path" {
  description = "Caminho do health check do target group do api."
  type        = string
  default     = "/healthz"
}

variable "idle_timeout" {
  description = <<-EOT
    Timeout de conexão ociosa do ALB, em segundos.

    O endpoint SSE (GET /accounts/{id}/events) mantém a conexão aberta
    indefinidamente e pode ficar minutos sem tráfego enquanto nada acontece na
    conta. Com o padrão de 60s o ALB derrubaria toda conexão de inbox parada
    por um minuto, e o SPA reconectaria em loop.

    3600s dá folga de sobra; o servidor ainda deve mandar um comentário de
    heartbeat (":\n\n") a cada ~20s para atravessar proxies intermediários e
    detectar cliente morto. Este valor é o teto, não o mecanismo.
  EOT
  type        = number
  default     = 3600

  validation {
    condition     = var.idle_timeout >= 60 && var.idle_timeout <= 4000
    error_message = "idle_timeout precisa ficar entre 60 e 4000 segundos (limite do ALB)."
  }
}

variable "ingress_cidr_blocks" {
  description = "De onde o ALB aceita tráfego. 0.0.0.0/0 é o normal para um painel público; restrinja em staging se quiser."
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "ssl_policy" {
  description = "Política TLS do listener HTTPS."
  type        = string
  default     = "ELBSecurityPolicy-TLS13-1-2-2021-06"
}

variable "enable_blue_green" {
  description = "Cria o listener de teste que o CodeDeploy usa para validar o target group verde antes de trocar o tráfego."
  type        = bool
  default     = false
}

variable "test_listener_port" {
  description = "Porta do listener de teste do blue/green."
  type        = number
  default     = 8443
}

variable "enable_deletion_protection" {
  description = "Impede `terraform destroy` de apagar o ALB. Ligado em prod."
  type        = bool
  default     = false
}

variable "deregistration_delay" {
  description = <<-EOT
    Segundos que o ALB espera drenando conexões antes de tirar um target.

    Precisa ser maior que o turno de IA mais longo em voo, mas conexões SSE
    ficam abertas para sempre — elas seriam contadas até o fim do prazo. 120s
    é o meio-termo: cobre uma requisição HTTP normal e força o SPA a
    reconectar rápido no deploy, o que o EventSource já sabe fazer.
  EOT
  type        = number
  default     = 120
}

variable "access_logs_bucket" {
  description = "Bucket S3 para os access logs do ALB. Vazio desliga os logs."
  type        = string
  default     = ""
}
