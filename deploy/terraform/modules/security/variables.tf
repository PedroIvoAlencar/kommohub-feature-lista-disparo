variable "name_prefix" {
  description = "Prefixo dos nomes de chaves, aliases e segredos (ex.: kommohub-staging)."
  type        = string
}

variable "kms_deletion_window_in_days" {
  description = "Janela de espera antes de a CMK ser efetivamente destruída. 30 em prod dá tempo de reverter um erro."
  type        = number
  default     = 30

  validation {
    condition     = var.kms_deletion_window_in_days >= 7 && var.kms_deletion_window_in_days <= 30
    error_message = "A janela de deleção do KMS precisa ficar entre 7 e 30 dias."
  }
}

variable "secret_recovery_window_in_days" {
  description = "Janela de recuperação ao apagar um segredo. 0 apaga na hora — use 0 só em staging."
  type        = number
  default     = 7
}

variable "enable_key_rotation" {
  description = "Rotação anual automática do material da CMK. Não reencripta o que já existe; o KMS mantém as versões antigas para decrypt."
  type        = bool
  default     = true
}
