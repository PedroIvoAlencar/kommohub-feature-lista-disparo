output "identifier" {
  description = "Identificador da instância — dimensão DBInstanceIdentifier nos alarmes."
  value       = aws_db_instance.this.identifier
}

output "address" {
  description = "Hostname do endpoint do banco."
  value       = aws_db_instance.this.address
}

output "endpoint" {
  description = "Endpoint no formato host:porta."
  value       = aws_db_instance.this.endpoint
}

output "port" {
  description = "Porta do PostgreSQL."
  value       = aws_db_instance.this.port
}

output "security_group_id" {
  description = "Security group do banco."
  value       = aws_security_group.this.id
}

output "secret_arn" {
  description = "ARN do segredo com as credenciais. O ECS injeta a chave `url` como DATABASE_URL."
  value       = aws_secretsmanager_secret.db.arn
}

output "database_url_secret_ref" {
  description = "Referência pronta para o campo `secrets` da task definition — o ECS resolve o JSON pela chave."
  value       = "${aws_secretsmanager_secret.db.arn}:url::"
}

output "max_connections" {
  description = "Teto configurado de conexões. O alarme da §10 usa 80% deste número."
  value       = var.max_connections
}
