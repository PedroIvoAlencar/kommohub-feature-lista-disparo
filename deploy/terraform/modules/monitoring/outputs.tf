output "sns_topic_arn" {
  description = "Tópico que recebe todos os alarmes. Ligue o PagerDuty ou o webhook do WhatsApp aqui."
  value       = aws_sns_topic.alarms.arn
}

output "rollback_alarm_names" {
  description = <<-EOT
    Alarmes que o CodeDeploy observa durante um deploy blue/green em prod.
    Se qualquer um disparar na janela de espera, o deploy é revertido sozinho.
    Só entram alarmes que uma versão ruim faria disparar em minutos.
  EOT
  value = [
    aws_cloudwatch_metric_alarm.target_5xx.alarm_name,
    aws_cloudwatch_metric_alarm.elb_5xx.alarm_name,
    aws_cloudwatch_metric_alarm.unhealthy_hosts.alarm_name,
    aws_cloudwatch_metric_alarm.latency.alarm_name,
  ]
}

output "alarm_names" {
  description = "Todos os alarmes criados, para inventário e para o runbook."
  value = concat(
    [
      aws_cloudwatch_metric_alarm.target_5xx.alarm_name,
      aws_cloudwatch_metric_alarm.elb_5xx.alarm_name,
      aws_cloudwatch_metric_alarm.unhealthy_hosts.alarm_name,
      aws_cloudwatch_metric_alarm.latency.alarm_name,
      aws_cloudwatch_metric_alarm.queue_depth.alarm_name,
      aws_cloudwatch_metric_alarm.rds_connections.alarm_name,
      aws_cloudwatch_metric_alarm.rds_cpu.alarm_name,
      aws_cloudwatch_metric_alarm.rds_storage.alarm_name,
      aws_cloudwatch_metric_alarm.redis_memory.alarm_name,
      aws_cloudwatch_metric_alarm.redis_evictions.alarm_name,
      aws_cloudwatch_metric_alarm.worker_sem_task.alarm_name,
    ],
    [for a in aws_cloudwatch_metric_alarm.ecs_cpu : a.alarm_name],
  )
}

output "dashboard_name" {
  description = "Nome do dashboard do CloudWatch, ou vazio se não foi criado."
  value       = var.create_dashboard ? aws_cloudwatch_dashboard.this[0].dashboard_name : ""
}
