output "state_bucket" {
  description = "Bucket do state. Vai no `bucket` do backend.tf de cada ambiente."
  value       = aws_s3_bucket.state.id
}

output "lock_table" {
  description = "Tabela de lock. Vai no `dynamodb_table` do backend.tf."
  value       = aws_dynamodb_table.lock.name
}

output "account_id" {
  description = "Conta AWS onde tudo isto foi criado."
  value       = data.aws_caller_identity.current.account_id
}

output "ecr_repository_name" {
  description = "Repositório de imagens compartilhado. Vai na variável ecr_repository_name dos dois ambientes."
  value       = module.ecr.repository_name
}

output "ecr_repository_url" {
  description = "Destino do `docker push` no CI."
  value       = module.ecr.repository_url
}

output "ecr_repository_arn" {
  description = "ARN do repositório — útil se um dia a policy das roles de deploy for restringida."
  value       = module.ecr.repository_arn
}

output "github_oidc_provider_arn" {
  description = "ARN do provedor OIDC do GitHub."
  value       = var.create_github_oidc ? aws_iam_openid_connect_provider.github[0].arn : ""
}

output "staging_deploy_role_arn" {
  description = "Valor do secret AWS_DEPLOY_ROLE_STAGING no GitHub."
  value       = var.create_github_oidc ? aws_iam_role.staging_deploy[0].arn : ""
}

output "prod_deploy_role_arn" {
  description = "Valor do secret AWS_DEPLOY_ROLE_PROD no GitHub."
  value       = var.create_github_oidc ? aws_iam_role.prod_deploy[0].arn : ""
}

output "plan_role_arn" {
  description = "Valor do secret AWS_PLAN_ROLE no GitHub."
  value       = var.create_github_oidc && var.create_plan_role ? aws_iam_role.plan[0].arn : ""
}
