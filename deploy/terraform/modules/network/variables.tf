variable "name_prefix" {
  description = "Prefixo aplicado ao nome de todos os recursos da rede (ex.: kommohub-staging)."
  type        = string
}

variable "cidr_block" {
  description = "Bloco CIDR da VPC. Precisa ser grande o bastante para as subnets públicas e privadas de todas as AZs."
  type        = string

  validation {
    condition     = can(cidrhost(var.cidr_block, 0))
    error_message = "cidr_block precisa ser um CIDR IPv4 válido (ex.: 10.20.0.0/16)."
  }
}

variable "availability_zones" {
  description = "AZs onde a VPC será distribuída. A §8 do plano pede 2 AZs; mais AZs aumentam custo de NAT em prod."
  type        = list(string)

  validation {
    condition     = length(var.availability_zones) >= 2
    error_message = "É preciso pelo menos 2 AZs — RDS Multi-AZ e ALB exigem duas subnets em zonas distintas."
  }
}

variable "subnet_newbits" {
  description = "Bits adicionais usados por cidrsubnet() para fatiar a VPC. Com /16 e newbits 4 saem subnets /20."
  type        = number
  default     = 4
}

variable "single_nat_gateway" {
  description = "true cria um único NAT Gateway compartilhado (staging, ~35 USD/mês); false cria um por AZ (prod, sem SPOF e sem tráfego cross-AZ)."
  type        = bool
  default     = true
}

variable "enable_flow_logs" {
  description = "Liga VPC Flow Logs para o CloudWatch. Útil para auditoria e para depurar security groups; custa por GB ingerido."
  type        = bool
  default     = false
}

variable "flow_logs_retention_days" {
  description = "Retenção em dias do log group dos VPC Flow Logs."
  type        = number
  default     = 30
}

variable "enable_interface_endpoints" {
  description = "Cria VPC endpoints de interface (ECR, Logs, Secrets Manager, KMS). Permite reduzir ou eliminar o NAT — ver a nota de custo da §8 do plano."
  type        = bool
  default     = false
}
