output "replication_group_id" {
  description = "ID do replication group — dimensão CacheClusterId/ReplicationGroupId nos alarmes."
  value       = aws_elasticache_replication_group.this.id
}

output "primary_endpoint" {
  description = "Endpoint de escrita."
  value       = aws_elasticache_replication_group.this.primary_endpoint_address
}

output "reader_endpoint" {
  description = "Endpoint de leitura. Só existe de fato quando há réplica."
  value       = aws_elasticache_replication_group.this.reader_endpoint_address
}

output "port" {
  description = "Porta do Redis."
  value       = aws_elasticache_replication_group.this.port
}

output "security_group_id" {
  description = "Security group do Redis."
  value       = aws_security_group.this.id
}

output "secret_arn" {
  description = "ARN do segredo com endpoint e auth token."
  value       = aws_secretsmanager_secret.redis.arn
}

output "redis_url_secret_ref" {
  description = "Referência pronta para o campo `secrets` da task definition (chave `url` do JSON)."
  value       = "${aws_secretsmanager_secret.redis.arn}:url::"
}

output "addr" {
  description = "host:porta, no formato esperado pela variável REDIS_ADDR."
  value       = "${aws_elasticache_replication_group.this.primary_endpoint_address}:${aws_elasticache_replication_group.this.port}"
}
