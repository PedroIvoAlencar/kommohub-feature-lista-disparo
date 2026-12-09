variable "repository_name" {
  description = "Nome do repositório ECR. Imagem única para api, worker e migrate — o comando é que muda (§7 do plano)."
  type        = string
}

variable "keep_last_images" {
  description = "Quantas imagens manter antes de expirar as mais antigas."
  type        = number
  default     = 20
}

variable "untagged_expire_days" {
  description = "Dias até uma imagem sem tag ser expirada. Sobram de builds interrompidos e de camadas órfãs."
  type        = number
  default     = 1
}

variable "image_tag_mutability" {
  description = "IMMUTABLE impede sobrescrever uma tag existente. Como o CI tagueia por SHA do commit, IMMUTABLE é seguro e garante que staging e prod rodem o mesmo bit."
  type        = string
  default     = "IMMUTABLE"

  validation {
    condition     = contains(["MUTABLE", "IMMUTABLE"], var.image_tag_mutability)
    error_message = "image_tag_mutability precisa ser MUTABLE ou IMMUTABLE."
  }
}

variable "kms_key_arn" {
  description = "CMK usada para cifrar as camadas no ECR. Vazio usa a criptografia AES256 gerenciada pela AWS."
  type        = string
  default     = ""
}

variable "force_delete" {
  description = "Permite destruir o repositório mesmo com imagens dentro. true só em staging."
  type        = bool
  default     = false
}
