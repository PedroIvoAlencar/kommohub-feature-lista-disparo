# Painel operacional mínimo: o que se olha às 3 da manhã. As métricas de
# negócio da §10 (latência do turno de IA, custo por conta, taxa de handoff)
# entram aqui conforme a aplicação começar a publicá-las.
resource "aws_cloudwatch_dashboard" "this" {
  count = var.create_dashboard ? 1 : 0

  dashboard_name = "${var.name_prefix}-operacao"

  dashboard_body = jsonencode({
    widgets = [
      {
        type   = "metric"
        x      = 0
        y      = 0
        width  = 12
        height = 6
        properties = {
          title  = "ALB — requisições e erros"
          region = data.aws_region.current.name
          view   = "timeSeries"
          stat   = "Sum"
          period = 300
          metrics = [
            ["AWS/ApplicationELB", "RequestCount", "LoadBalancer", var.alb_arn_suffix],
            [".", "HTTPCode_Target_5XX_Count", ".", "."],
            [".", "HTTPCode_ELB_5XX_Count", ".", "."],
            [".", "HTTPCode_Target_4XX_Count", ".", "."],
          ]
        }
      },
      {
        type   = "metric"
        x      = 12
        y      = 0
        width  = 12
        height = 6
        properties = {
          title  = "ALB — latência"
          region = data.aws_region.current.name
          view   = "timeSeries"
          period = 300
          metrics = [
            ["AWS/ApplicationELB", "TargetResponseTime", "LoadBalancer", var.alb_arn_suffix, { stat = "p50" }],
            ["...", { stat = "p95" }],
            ["...", { stat = "p99" }],
          ]
        }
      },
      {
        type   = "metric"
        x      = 0
        y      = 6
        width  = 12
        height = 6
        properties = {
          title  = "Fila (publicada pela aplicação)"
          region = data.aws_region.current.name
          view   = "timeSeries"
          stat   = "Average"
          period = 300
          metrics = [
            [var.queue_metric_namespace, var.queue_depth_metric_name, "Environment", var.environment, "Service", "worker"],
            [".", "QueueBacklogPerTask", ".", ".", ".", "."],
          ]
        }
      },
      {
        type   = "metric"
        x      = 12
        y      = 6
        width  = 12
        height = 6
        properties = {
          title  = "ECS — CPU por serviço"
          region = data.aws_region.current.name
          view   = "timeSeries"
          stat   = "Average"
          period = 300
          metrics = [
            ["AWS/ECS", "CPUUtilization", "ClusterName", var.ecs_cluster_name, "ServiceName", var.api_service_name],
            [".", ".", ".", ".", ".", var.worker_service_name],
            [".", "MemoryUtilization", ".", ".", ".", var.api_service_name],
            [".", ".", ".", ".", ".", var.worker_service_name],
          ]
        }
      },
      {
        type   = "metric"
        x      = 0
        y      = 12
        width  = 12
        height = 6
        properties = {
          title  = "RDS"
          region = data.aws_region.current.name
          view   = "timeSeries"
          period = 300
          metrics = [
            ["AWS/RDS", "DatabaseConnections", "DBInstanceIdentifier", var.rds_identifier, { stat = "Maximum" }],
            [".", "CPUUtilization", ".", ".", { stat = "Average" }],
            [".", "ReadLatency", ".", ".", { stat = "Average" }],
            [".", "WriteLatency", ".", ".", { stat = "Average" }],
          ]
        }
      },
      {
        type   = "metric"
        x      = 12
        y      = 12
        width  = 12
        height = 6
        properties = {
          title  = "Redis"
          region = data.aws_region.current.name
          view   = "timeSeries"
          period = 300
          metrics = [
            ["AWS/ElastiCache", "DatabaseMemoryUsagePercentage", "ReplicationGroupId", var.redis_replication_group_id, { stat = "Average" }],
            [".", "EngineCPUUtilization", ".", ".", { stat = "Average" }],
            [".", "CurrConnections", ".", ".", { stat = "Average" }],
            [".", "Evictions", ".", ".", { stat = "Sum" }],
          ]
        }
      },
    ]
  })
}
