data "aws_region" "current" {}

resource "aws_sns_topic" "alarms" {
  name              = "${var.name_prefix}-alarms"
  kms_master_key_id = var.sns_kms_key_id == "" ? null : var.sns_kms_key_id

  tags = {
    Name = "${var.name_prefix}-alarms"
  }
}

resource "aws_sns_topic_subscription" "email" {
  count = length(var.alarm_emails)

  topic_arn = aws_sns_topic.alarms.arn
  protocol  = "email"
  endpoint  = var.alarm_emails[count.index]
}

locals {
  # Toda régua notifica na subida E na volta. Alarme que só avisa quando quebra
  # ensina o time a ignorar a caixa de entrada.
  actions = [aws_sns_topic.alarms.arn]
}

# ================================================================== §10 — 5xx

# "erro 5xx acima do limiar". Dois alarmes porque as duas fontes têm causas
# diferentes: HTTPCode_Target_5XX é a aplicação devolvendo erro;
# HTTPCode_ELB_5XX_Count é o ALB não conseguindo sequer falar com um target
# (nenhuma task saudável, timeout de conexão, target reciclando).
resource "aws_cloudwatch_metric_alarm" "target_5xx" {
  alarm_name        = "${var.name_prefix}-api-5xx"
  alarm_description = "A aplicação está devolvendo 5xx acima do aceitável"

  namespace   = "AWS/ApplicationELB"
  metric_name = "HTTPCode_Target_5XX_Count"
  statistic   = "Sum"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.http_5xx_threshold
  evaluation_periods  = 1
  treat_missing_data  = "notBreaching"

  dimensions = {
    LoadBalancer = var.alb_arn_suffix
    TargetGroup  = var.target_group_arn_suffix
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "elb_5xx" {
  alarm_name        = "${var.name_prefix}-alb-5xx"
  alarm_description = "O ALB está falhando antes de alcançar a aplicação"

  namespace   = "AWS/ApplicationELB"
  metric_name = "HTTPCode_ELB_5XX_Count"
  statistic   = "Sum"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.http_5xx_threshold
  evaluation_periods  = 1
  treat_missing_data  = "notBreaching"

  dimensions = {
    LoadBalancer = var.alb_arn_suffix
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "unhealthy_hosts" {
  alarm_name        = "${var.name_prefix}-api-sem-target-saudavel"
  alarm_description = "Nenhuma task do api passando no health check /healthz"

  namespace   = "AWS/ApplicationELB"
  metric_name = "HealthyHostCount"
  statistic   = "Minimum"
  period      = 60

  comparison_operator = "LessThanThreshold"
  threshold           = 1
  evaluation_periods  = 2
  treat_missing_data  = "breaching"

  dimensions = {
    LoadBalancer = var.alb_arn_suffix
    TargetGroup  = var.target_group_arn_suffix
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "latency" {
  alarm_name        = "${var.name_prefix}-api-latencia-p95"
  alarm_description = "p95 de latência do api acima do alvo"

  namespace          = "AWS/ApplicationELB"
  metric_name        = "TargetResponseTime"
  extended_statistic = "p95"
  period             = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.target_p95_latency_seconds
  evaluation_periods  = 3
  treat_missing_data  = "notBreaching"

  dimensions = {
    LoadBalancer = var.alb_arn_suffix
    TargetGroup  = var.target_group_arn_suffix
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

# ================================================================== §10 — fila

# "fila crescendo sem consumo". A métrica é publicada pela APLICAÇÃO (ver
# modules/ecs/autoscaling.tf). treat_missing_data = "missing" é deliberado:
# enquanto o coletor não existir, o alarme fica em INSUFFICIENT_DATA e essa
# lacuna aparece no console — o que é melhor do que fingir que está tudo bem.
resource "aws_cloudwatch_metric_alarm" "queue_depth" {
  alarm_name        = "${var.name_prefix}-fila-crescendo"
  alarm_description = "Profundidade da fila do asynq acima do limiar por vários períodos — worker travado ou dependência externa fora"

  namespace   = var.queue_metric_namespace
  metric_name = var.queue_depth_metric_name
  statistic   = "Average"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.queue_depth_threshold
  evaluation_periods  = var.queue_depth_evaluation_periods
  treat_missing_data  = "missing"

  dimensions = {
    Environment = var.environment
    Service     = "worker"
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

# ================================================================== §10 — RDS

# "RDS com conexões saturadas". O limiar é derivado do max_connections do
# parameter group, não um número solto: mudar o parâmetro move o alarme junto.
resource "aws_cloudwatch_metric_alarm" "rds_connections" {
  alarm_name        = "${var.name_prefix}-rds-conexoes"
  alarm_description = "Conexões do PostgreSQL passando de ${floor(var.rds_connections_threshold_ratio * 100)}% do teto — provável vazamento de pool ou task demais"

  namespace   = "AWS/RDS"
  metric_name = "DatabaseConnections"
  statistic   = "Maximum"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = floor(var.rds_max_connections * var.rds_connections_threshold_ratio)
  evaluation_periods  = 2
  treat_missing_data  = "notBreaching"

  dimensions = {
    DBInstanceIdentifier = var.rds_identifier
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "rds_cpu" {
  alarm_name        = "${var.name_prefix}-rds-cpu"
  alarm_description = "CPU do RDS alta de forma sustentada"

  namespace   = "AWS/RDS"
  metric_name = "CPUUtilization"
  statistic   = "Average"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.rds_cpu_threshold
  evaluation_periods  = 3
  treat_missing_data  = "notBreaching"

  dimensions = {
    DBInstanceIdentifier = var.rds_identifier
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "rds_storage" {
  alarm_name        = "${var.name_prefix}-rds-espaco-livre"
  alarm_description = "Espaço livre no RDS abaixo do piso"

  namespace   = "AWS/RDS"
  metric_name = "FreeStorageSpace"
  statistic   = "Minimum"
  period      = 300

  comparison_operator = "LessThanThreshold"
  threshold           = var.rds_free_storage_bytes
  evaluation_periods  = 1
  treat_missing_data  = "notBreaching"

  dimensions = {
    DBInstanceIdentifier = var.rds_identifier
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

# ================================================================== Redis

resource "aws_cloudwatch_metric_alarm" "redis_memory" {
  alarm_name        = "${var.name_prefix}-redis-memoria"
  alarm_description = "Memória do Redis alta. Com noeviction, encher = escrita recusada e job de cadência perdido"

  namespace   = "AWS/ElastiCache"
  metric_name = "DatabaseMemoryUsagePercentage"
  statistic   = "Average"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.redis_memory_threshold
  evaluation_periods  = 2
  treat_missing_data  = "notBreaching"

  dimensions = {
    ReplicationGroupId = var.redis_replication_group_id
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "redis_evictions" {
  alarm_name        = "${var.name_prefix}-redis-eviccoes"
  alarm_description = "O Redis está descartando chaves — não deveria acontecer nunca com noeviction; se acontecer, alguém mudou a política"

  namespace   = "AWS/ElastiCache"
  metric_name = "Evictions"
  statistic   = "Sum"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = 0
  evaluation_periods  = 1
  treat_missing_data  = "notBreaching"

  dimensions = {
    ReplicationGroupId = var.redis_replication_group_id
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

# ================================================================== ECS

resource "aws_cloudwatch_metric_alarm" "ecs_cpu" {
  for_each = {
    api    = var.api_service_name
    worker = var.worker_service_name
  }

  alarm_name        = "${var.name_prefix}-${each.key}-cpu"
  alarm_description = "CPU do serviço ${each.key} no teto mesmo com autoscaling — provável limite de capacidade atingido"

  namespace   = "AWS/ECS"
  metric_name = "CPUUtilization"
  statistic   = "Average"
  period      = 300

  comparison_operator = "GreaterThanThreshold"
  threshold           = var.ecs_cpu_threshold
  evaluation_periods  = 3
  treat_missing_data  = "notBreaching"

  dimensions = {
    ClusterName = var.ecs_cluster_name
    ServiceName = each.value
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}

resource "aws_cloudwatch_metric_alarm" "worker_sem_task" {
  alarm_name        = "${var.name_prefix}-worker-sem-task"
  alarm_description = "Nenhuma task do worker rodando: cadências, digest e turnos de IA param sem ninguém perceber pelo painel"

  # RunningTaskCount não existe em AWS/ECS — só o Container Insights publica,
  # em ECS/ContainerInsights. Este alarme depende de o cluster ter Container
  # Insights ligado (modules/ecs, variável container_insights).
  namespace   = "ECS/ContainerInsights"
  metric_name = "RunningTaskCount"
  statistic   = "Minimum"
  period      = 60

  comparison_operator = "LessThanThreshold"
  threshold           = 1
  evaluation_periods  = 3
  treat_missing_data  = "breaching"

  dimensions = {
    ClusterName = var.ecs_cluster_name
    ServiceName = var.worker_service_name
  }

  alarm_actions = local.actions
  ok_actions    = local.actions
}
