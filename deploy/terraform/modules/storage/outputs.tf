output "media_bucket_name" {
  description = "Nome do bucket de mídia — vai como variável de ambiente para a aplicação."
  value       = aws_s3_bucket.media.id
}

output "media_bucket_arn" {
  description = "ARN do bucket de mídia. A policy do task role é escrita em cima dele."
  value       = aws_s3_bucket.media.arn
}

output "frontend_bucket_name" {
  description = "Bucket do SPA — destino do `aws s3 sync` no deploy do frontend."
  value       = aws_s3_bucket.frontend.id
}

output "frontend_bucket_arn" {
  description = "ARN do bucket do SPA."
  value       = aws_s3_bucket.frontend.arn
}

output "cloudfront_distribution_id" {
  description = "ID da distribuição — necessário para a invalidação de cache no deploy."
  value       = aws_cloudfront_distribution.frontend.id
}

output "cloudfront_domain_name" {
  description = "Domínio da distribuição. Alvo do registro ALIAS de app. no Route53."
  value       = aws_cloudfront_distribution.frontend.domain_name
}

output "cloudfront_hosted_zone_id" {
  description = "Hosted zone do CloudFront, necessária para o ALIAS."
  value       = aws_cloudfront_distribution.frontend.hosted_zone_id
}

output "cloudfront_arn" {
  description = "ARN da distribuição."
  value       = aws_cloudfront_distribution.frontend.arn
}
