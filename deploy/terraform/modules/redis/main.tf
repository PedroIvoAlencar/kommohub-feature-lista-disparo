locals {
  # Modo não-clusterizado: um primário mais N réplicas. O asynq não usa Redis
  # Cluster, e as chaves de lock e debounce não são hash-tagged — cluster mode
  # quebraria os comandos multi-chave.
  cluster_count = 1 + var.replica_count

  # Failover automático e Multi-AZ só existem com pelo menos uma réplica.
  failover_enabled = var.replica_count > 0
}

resource "aws_elasticache_subnet_group" "this" {
  name        = "${var.name_prefix}-redis"
  description = "Subnets privadas do Redis do KommoHub"
  subnet_ids  = var.private_subnet_ids

  tags = {
    Name = "${var.name_prefix}-redis"
  }
}

resource "aws_security_group" "this" {
  name        = "${var.name_prefix}-redis"
  description = "Redis — só aceita conexão dos security groups do ECS"
  vpc_id      = var.vpc_id

  tags = {
    Name = "${var.name_prefix}-redis"
  }
}

resource "aws_vpc_security_group_ingress_rule" "from_ecs" {
  count = length(var.allowed_security_group_ids)

  security_group_id            = aws_security_group.this.id
  description                  = "Redis a partir das tasks do ECS"
  referenced_security_group_id = var.allowed_security_group_ids[count.index]
  from_port                    = 6379
  to_port                      = 6379
  ip_protocol                  = "tcp"
}

resource "aws_elasticache_parameter_group" "this" {
  name        = "${var.name_prefix}-redis"
  family      = var.parameter_group_family
  description = "Parâmetros do Redis do KommoHub"

  parameter {
    name  = "maxmemory-policy"
    value = var.maxmemory_policy
  }

  # O asynq assina eventos de expiração de chave para tarefas agendadas.
  # Sem notify-keyspace-events, o debounce por conversa (§4.2) não acorda.
  parameter {
    name  = "notify-keyspace-events"
    value = "gxE"
  }

  # aws_elasticache_parameter_group não aceita name_prefix, então não dá para
  # usar create_before_destroy com nome fixo. Trocar de família (redis7 ->
  # redis8) é uma migração manual em dois passos.

  tags = {
    Name = "${var.name_prefix}-redis"
  }
}

# ------------------------------------------------------------------ auth token

resource "random_password" "auth_token" {
  count = var.auth_token_enabled ? 1 : 0

  length  = 64
  special = false # o AUTH do ElastiCache aceita só [a-zA-Z0-9] e alguns símbolos; evitamos o problema
}

resource "aws_secretsmanager_secret" "redis" {
  name                    = "${var.name_prefix}/redis"
  description             = "Endpoint e auth token do Redis do KommoHub"
  kms_key_id              = var.kms_key_arn
  recovery_window_in_days = var.secret_recovery_window_in_days
}

resource "aws_secretsmanager_secret_version" "redis" {
  secret_id = aws_secretsmanager_secret.redis.id

  secret_string = jsonencode({
    host       = aws_elasticache_replication_group.this.primary_endpoint_address
    reader     = aws_elasticache_replication_group.this.reader_endpoint_address
    port       = aws_elasticache_replication_group.this.port
    auth_token = var.auth_token_enabled ? random_password.auth_token[0].result : ""
    # rediss:// (com dois s) = TLS. O go-redis exige isso quando o transit
    # encryption está ligado.
    url = format(
      "rediss://%s%s:%s/0",
      var.auth_token_enabled ? ":${urlencode(random_password.auth_token[0].result)}@" : "",
      aws_elasticache_replication_group.this.primary_endpoint_address,
      aws_elasticache_replication_group.this.port,
    )
  })
}

# ------------------------------------------------------------------ logs

resource "aws_cloudwatch_log_group" "slow" {
  name              = "/aws/elasticache/${var.name_prefix}/slow-log"
  retention_in_days = var.log_retention_days
}

resource "aws_cloudwatch_log_group" "engine" {
  name              = "/aws/elasticache/${var.name_prefix}/engine-log"
  retention_in_days = var.log_retention_days
}

# ------------------------------------------------------------------ cluster

resource "aws_elasticache_replication_group" "this" {
  replication_group_id = "${var.name_prefix}-redis"
  description          = "Filas, locks, debounce, rate limit, pub/sub e cache do KommoHub"

  engine               = "redis"
  engine_version       = var.engine_version
  node_type            = var.node_type
  port                 = 6379
  parameter_group_name = aws_elasticache_parameter_group.this.name

  num_cache_clusters         = local.cluster_count
  automatic_failover_enabled = local.failover_enabled
  multi_az_enabled           = local.failover_enabled

  subnet_group_name  = aws_elasticache_subnet_group.this.name
  security_group_ids = [aws_security_group.this.id]

  at_rest_encryption_enabled = true
  kms_key_id                 = var.kms_key_arn
  transit_encryption_enabled = true
  auth_token                 = var.auth_token_enabled ? random_password.auth_token[0].result : null
  auth_token_update_strategy = var.auth_token_enabled ? "ROTATE" : null

  # Ver a nota em snapshot_retention_days: AOF não existe no ElastiCache
  # moderno; durabilidade = réplica em outra AZ + snapshot diário.
  snapshot_retention_limit = var.snapshot_retention_days
  snapshot_window          = var.snapshot_window
  maintenance_window       = var.maintenance_window

  auto_minor_version_upgrade = true
  apply_immediately          = var.apply_immediately

  log_delivery_configuration {
    destination      = aws_cloudwatch_log_group.slow.name
    destination_type = "cloudwatch-logs"
    log_format       = "json"
    log_type         = "slow-log"
  }

  log_delivery_configuration {
    destination      = aws_cloudwatch_log_group.engine.name
    destination_type = "cloudwatch-logs"
    log_format       = "json"
    log_type         = "engine-log"
  }

  tags = {
    Name = "${var.name_prefix}-redis"
  }

  lifecycle {
    ignore_changes = [engine_version]
  }
}
