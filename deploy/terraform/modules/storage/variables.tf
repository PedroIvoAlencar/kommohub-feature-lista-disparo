variable "name_prefix" {
  description = "Prefixo dos nomes dos buckets e da distribuição."
  type        = string
}

variable "media_bucket_name" {
  description = "Nome do bucket de mídia (áudios do WhatsApp, exports LGPD). Nome de bucket é global — inclua a conta ou um sufixo único."
  type        = string
}

variable "frontend_bucket_name" {
  description = "Nome do bucket que guarda o build do SPA. Privado; quem serve é o CloudFront."
  type        = string
}

variable "kms_key_arn" {
  description = "CMK usada no SSE-KMS do bucket de mídia."
  type        = string
}

variable "media_transition_days" {
  description = "Dias até um objeto de mídia migrar para STANDARD_IA. Áudio de conversa quase nunca é relido depois da primeira semana."
  type        = number
  default     = 30
}

variable "media_expiration_days" {
  description = <<-EOT
    Dias até a mídia ser apagada.

    Este é o teto de infraestrutura, não a retenção LGPD do produto: a retenção
    por conta (90/180/365 ou "manter tudo", §2.11) é aplicada pelo job de
    expurgo da aplicação, que sabe a que conta cada objeto pertence. Deixe este
    valor igual ou maior que a maior retenção contratada, senão o S3 apaga
    mídia que o produto prometeu guardar.
  EOT
  type        = number
  default     = 400
}

variable "media_cors_origins" {
  description = "Origens autorizadas a ler mídia por URL pré-assinada direto do browser (player de áudio do inbox)."
  type        = list(string)
  default     = []
}

variable "force_destroy" {
  description = "Permite destruir buckets com conteúdo. true só em staging."
  type        = bool
  default     = false
}

variable "cloudfront_aliases" {
  description = "Domínios servidos pela distribuição (ex.: [\"app.kommohub.com.br\"]). Vazio usa o domínio *.cloudfront.net."
  type        = list(string)
  default     = []
}

variable "cloudfront_certificate_arn" {
  description = "Certificado ACM da distribuição. Precisa estar em us-east-1 — exigência do CloudFront. Vazio usa o certificado padrão do CloudFront."
  type        = string
  default     = ""
}

variable "cloudfront_price_class" {
  description = "PriceClass_100 (EUA/Europa) é o mais barato; PriceClass_All inclui América do Sul, que é onde estão os usuários."
  type        = string
  default     = "PriceClass_All"

  validation {
    condition     = contains(["PriceClass_100", "PriceClass_200", "PriceClass_All"], var.cloudfront_price_class)
    error_message = "cloudfront_price_class precisa ser PriceClass_100, PriceClass_200 ou PriceClass_All."
  }
}

variable "cloudfront_web_acl_arn" {
  description = "Web ACL WAFv2 de escopo CLOUDFRONT (precisa ser criado em us-east-1). Vazio deixa a distribuição sem WAF."
  type        = string
  default     = ""
}
