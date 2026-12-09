output "repository_url" {
  description = "URL do repositório, sem tag. O CI faz push de <url>:<sha>."
  value       = aws_ecr_repository.this.repository_url
}

output "repository_arn" {
  description = "ARN do repositório — usado na policy do role OIDC do GitHub Actions."
  value       = aws_ecr_repository.this.arn
}

output "repository_name" {
  description = "Nome do repositório."
  value       = aws_ecr_repository.this.name
}

output "registry_id" {
  description = "ID da conta que hospeda o registry — entrada do `aws ecr get-login-password`."
  value       = aws_ecr_repository.this.registry_id
}
