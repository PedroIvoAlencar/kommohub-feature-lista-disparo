resource "aws_db_subnet_group" "this" {
  name        = "${var.name_prefix}-pg"
  description = "Subnets privadas do PostgreSQL do KommoHub"
  subnet_ids  = var.private_subnet_ids

  tags = {
    Name = "${var.name_prefix}-pg"
  }
}

resource "aws_security_group" "this" {
  name        = "${var.name_prefix}-rds"
  description = "PostgreSQL — só aceita conexão dos security groups do ECS"
  vpc_id      = var.vpc_id

  tags = {
    Name = "${var.name_prefix}-rds"
  }
}

# Sem regra por CIDR de propósito: quem entra é identidade (security group),
# não faixa de IP. Acesso de operador é por SSM port forwarding a partir de uma
# task do ECS, nunca por bastion com IP fixo.
resource "aws_vpc_security_group_ingress_rule" "from_ecs" {
  count = length(var.allowed_security_group_ids)

  security_group_id            = aws_security_group.this.id
  description                  = "PostgreSQL a partir das tasks do ECS"
  referenced_security_group_id = var.allowed_security_group_ids[count.index]
  from_port                    = 5432
  to_port                      = 5432
  ip_protocol                  = "tcp"
}

# ------------------------------------------------------------------ senha

# Gerada pelo Terraform, guardada no Secrets Manager e nunca escrita em lugar
# nenhum do repositório. Fica no state — por isso o bucket de state é privado,
# cifrado e versionado (ver bootstrap/).
resource "random_password" "master" {
  length  = 40
  special = true

  # O RDS recusa /, @, " e espaço na senha do master.
  override_special = "!#$%&*()-_=+[]{}<>:?"
}

resource "aws_secretsmanager_secret" "db" {
  name                    = "${var.name_prefix}/database"
  description             = "Credenciais do PostgreSQL do KommoHub"
  kms_key_id              = var.kms_key_arn
  recovery_window_in_days = var.secret_recovery_window_in_days
}

# A aplicação lê a chave "url" direto — o ECS injeta como DATABASE_URL,
# no mesmo formato do .env de desenvolvimento.
resource "aws_secretsmanager_secret_version" "db" {
  secret_id = aws_secretsmanager_secret.db.id

  secret_string = jsonencode({
    engine   = "postgres"
    username = var.master_username
    password = random_password.master.result
    host     = aws_db_instance.this.address
    port     = aws_db_instance.this.port
    dbname   = var.database_name
    url      = "postgres://${var.master_username}:${urlencode(random_password.master.result)}@${aws_db_instance.this.endpoint}/${var.database_name}?sslmode=require"
  })
}

# ------------------------------------------------------------------ parâmetros

# name_prefix (e não name) mais create_before_destroy: um upgrade de major do
# Postgres troca a família do parameter group, o que exige substituir o recurso
# — e o antigo não pode ser apagado enquanto a instância ainda aponta para ele.
resource "aws_db_parameter_group" "this" {
  name_prefix = "${var.name_prefix}-pg-"
  family      = var.parameter_group_family
  description = "Parâmetros do PostgreSQL do KommoHub"

  parameter {
    name  = "max_connections"
    value = tostring(var.max_connections)
    # max_connections é estático: mudar exige reboot da instância.
    apply_method = "pending-reboot"
  }

  parameter {
    name         = "log_min_duration_statement"
    value        = tostring(var.log_min_duration_ms)
    apply_method = "immediate"
  }

  # pg_stat_statements alimenta o Performance Insights com o texto normalizado
  # das queries — sem ele o PI mostra hash em vez de SQL.
  parameter {
    name         = "shared_preload_libraries"
    value        = "pg_stat_statements"
    apply_method = "pending-reboot"
  }

  parameter {
    name         = "log_connections"
    value        = "1"
    apply_method = "immediate"
  }

  parameter {
    name         = "log_disconnections"
    value        = "1"
    apply_method = "immediate"
  }

  # A §5 do plano usa Row-Level Security como segunda barreira do isolamento
  # multi-tenant. Se o usuário da aplicação fosse dono das tabelas, o RLS seria
  # ignorado para ele; forçar aqui não é possível por parâmetro, então a
  # migration precisa criar o usuário da aplicação como não-owner e rodar
  # ALTER TABLE ... FORCE ROW LEVEL SECURITY.

  lifecycle {
    create_before_destroy = true
  }

  tags = {
    Name = "${var.name_prefix}-pg"
  }
}

# ------------------------------------------------------------------ monitoring

data "aws_iam_policy_document" "monitoring_assume" {
  count = var.monitoring_interval > 0 ? 1 : 0

  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["monitoring.rds.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "monitoring" {
  count = var.monitoring_interval > 0 ? 1 : 0

  name               = "${var.name_prefix}-rds-monitoring"
  assume_role_policy = data.aws_iam_policy_document.monitoring_assume[0].json
}

resource "aws_iam_role_policy_attachment" "monitoring" {
  count = var.monitoring_interval > 0 ? 1 : 0

  role       = aws_iam_role.monitoring[0].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonRDSEnhancedMonitoringRole"
}

# ------------------------------------------------------------------ instância

resource "aws_db_instance" "this" {
  identifier = "${var.name_prefix}-pg"

  engine         = "postgres"
  engine_version = var.engine_version
  instance_class = var.instance_class

  db_name  = var.database_name
  username = var.master_username
  password = random_password.master.result
  port     = 5432

  storage_type          = "gp3"
  allocated_storage     = var.allocated_storage
  max_allocated_storage = var.max_allocated_storage
  storage_encrypted     = true
  kms_key_id            = var.kms_key_arn

  db_subnet_group_name   = aws_db_subnet_group.this.name
  vpc_security_group_ids = [aws_security_group.this.id]
  parameter_group_name   = aws_db_parameter_group.this.name
  publicly_accessible    = false
  multi_az               = var.multi_az

  # backup_retention_period > 0 é o que liga o PITR: a AWS passa a arquivar
  # os WAL continuamente e a restauração point-in-time cobre toda a janela.
  backup_retention_period   = var.backup_retention_days
  backup_window             = var.backup_window
  maintenance_window        = var.maintenance_window
  copy_tags_to_snapshot     = true
  delete_automated_backups  = false
  skip_final_snapshot       = var.skip_final_snapshot
  final_snapshot_identifier = var.skip_final_snapshot ? null : "${var.name_prefix}-pg-final"

  performance_insights_enabled          = true
  performance_insights_retention_period = var.performance_insights_retention_days
  performance_insights_kms_key_id       = var.kms_key_arn

  monitoring_interval = var.monitoring_interval
  monitoring_role_arn = var.monitoring_interval > 0 ? aws_iam_role.monitoring[0].arn : null

  enabled_cloudwatch_logs_exports = ["postgresql", "upgrade"]

  auto_minor_version_upgrade = true
  apply_immediately          = var.apply_immediately
  deletion_protection        = var.deletion_protection

  tags = {
    Name = "${var.name_prefix}-pg"
  }

  lifecycle {
    # A minor version sobe sozinha na janela de manutenção; o Terraform não
    # deve tentar rebaixá-la no apply seguinte.
    ignore_changes = [engine_version]
  }
}
