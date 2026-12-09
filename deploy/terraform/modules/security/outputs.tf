output "tenant_key_arn" {
  description = "ARN da CMK de envelope encryption dos segredos de tenant."
  value       = aws_kms_key.tenant.arn
}

output "tenant_key_id" {
  description = "Key ID da CMK de tenant — é o que a aplicação passa em GenerateDataKey."
  value       = aws_kms_key.tenant.key_id
}

output "tenant_key_alias" {
  description = "Alias da CMK de tenant."
  value       = aws_kms_alias.tenant.name
}

output "data_key_arn" {
  description = "ARN da CMK de criptografia em repouso (RDS, Redis, S3, Secrets Manager)."
  value       = aws_kms_key.data.arn
}

output "data_key_id" {
  description = "Key ID da CMK de dados."
  value       = aws_kms_key.data.key_id
}

output "jwt_secret_arn" {
  description = "ARN do segredo com a chave de assinatura dos JWT."
  value       = aws_secretsmanager_secret.jwt.arn
}

output "master_key_secret_arn" {
  description = "ARN do segredo com a chave mestra do envelope encryption."
  value       = aws_secretsmanager_secret.master_key.arn
}

output "openai_secret_arn" {
  description = "ARN do segredo com a chave global da OpenAI."
  value       = aws_secretsmanager_secret.openai.arn
}

output "secret_arns" {
  description = "Todos os ARNs de segredo criados aqui — a policy do execution role usa esta lista."
  value = [
    aws_secretsmanager_secret.jwt.arn,
    aws_secretsmanager_secret.master_key.arn,
    aws_secretsmanager_secret.openai.arn,
  ]
}
