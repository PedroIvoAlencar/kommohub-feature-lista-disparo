# ================================================================== api
#
# Duas políticas de target tracking rodando ao mesmo tempo. O Application Auto
# Scaling resolve o conflito escolhendo sempre a maior capacidade pedida — ou
# seja, escala por CPU OU por requisição, o que vier primeiro, e só reduz
# quando as duas concordam.

resource "aws_appautoscaling_target" "api" {
  service_namespace  = "ecs"
  resource_id        = "service/${aws_ecs_cluster.this.name}/${aws_ecs_service.api.name}"
  scalable_dimension = "ecs:service:DesiredCount"
  min_capacity       = var.api_min_capacity
  max_capacity       = var.api_max_capacity
}

resource "aws_appautoscaling_policy" "api_cpu" {
  name               = "${var.name_prefix}-api-cpu"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = aws_appautoscaling_target.api.service_namespace
  resource_id        = aws_appautoscaling_target.api.resource_id
  scalable_dimension = aws_appautoscaling_target.api.scalable_dimension

  target_tracking_scaling_policy_configuration {
    target_value       = var.api_cpu_target
    scale_in_cooldown  = var.scale_in_cooldown
    scale_out_cooldown = var.scale_out_cooldown

    predefined_metric_specification {
      predefined_metric_type = "ECSServiceAverageCPUUtilization"
    }
  }
}

resource "aws_appautoscaling_policy" "api_requests" {
  name               = "${var.name_prefix}-api-requests"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = aws_appautoscaling_target.api.service_namespace
  resource_id        = aws_appautoscaling_target.api.resource_id
  scalable_dimension = aws_appautoscaling_target.api.scalable_dimension

  target_tracking_scaling_policy_configuration {
    target_value       = var.api_requests_per_target
    scale_in_cooldown  = var.scale_in_cooldown
    scale_out_cooldown = var.scale_out_cooldown

    predefined_metric_specification {
      predefined_metric_type = "ALBRequestCountPerTarget"

      # O rótulo aponta para o target group AZUL. Num deploy blue/green o
      # tráfego passa a ser servido pelo verde e esta política deixa de ver
      # requisições até a próxima troca, quando o azul volta a ser o ativo.
      # Enquanto isso a política de CPU segura o serviço. Resolver de vez
      # exigiria recriar a política a cada deploy — não vale a complexidade.
      resource_label = var.alb_resource_label
    }
  }
}

# ================================================================== worker
#
# O worker não recebe requisição: ele consome fila. Escalar por CPU sozinho
# atrasaria a reação, porque uma fila de mil jobs esperando I/O da OpenAI quase
# não consome CPU. Por isso a política principal é a métrica custom de backlog.

resource "aws_appautoscaling_target" "worker" {
  service_namespace  = "ecs"
  resource_id        = "service/${aws_ecs_cluster.this.name}/${aws_ecs_service.worker.name}"
  scalable_dimension = "ecs:service:DesiredCount"
  min_capacity       = var.worker_min_capacity
  max_capacity       = var.worker_max_capacity
}

resource "aws_appautoscaling_policy" "worker_cpu" {
  name               = "${var.name_prefix}-worker-cpu"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = aws_appautoscaling_target.worker.service_namespace
  resource_id        = aws_appautoscaling_target.worker.resource_id
  scalable_dimension = aws_appautoscaling_target.worker.scalable_dimension

  target_tracking_scaling_policy_configuration {
    target_value       = var.worker_cpu_target
    scale_in_cooldown  = var.scale_in_cooldown
    scale_out_cooldown = var.scale_out_cooldown

    predefined_metric_specification {
      predefined_metric_type = "ECSServiceAverageCPUUtilization"
    }
  }
}

# >>> A APLICAÇÃO PUBLICA ESTA MÉTRICA. <<<
#
# Nada nesta infraestrutura produz KommoHub/Queue. Quem escreve é o coletor que
# roda dentro do próprio worker: a cada minuto ele consulta o asynq
# (asynq.Inspector.Queues()), soma pending + scheduled + retry e chama
# PutMetricData com as dimensões Environment e Service. A permissão para isso
# está no task role (iam.tf, statement PublicaMetricasDeNegocio).
#
# Consequência prática: até a fase 2 do plano, quando o coletor entrar no ar,
# esta política fica sem dados e o serviço escala apenas por CPU. Isso é
# silencioso — o Application Auto Scaling não reclama de métrica ausente. O
# alarme de profundidade de fila em modules/monitoring existe justamente para
# tornar essa ausência visível: ele fica em INSUFFICIENT_DATA enquanto ninguém
# publicar nada.
resource "aws_appautoscaling_policy" "worker_queue" {
  name               = "${var.name_prefix}-worker-queue-backlog"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = aws_appautoscaling_target.worker.service_namespace
  resource_id        = aws_appautoscaling_target.worker.resource_id
  scalable_dimension = aws_appautoscaling_target.worker.scalable_dimension

  target_tracking_scaling_policy_configuration {
    target_value       = var.worker_queue_backlog_target
    scale_in_cooldown  = var.scale_in_cooldown
    scale_out_cooldown = var.scale_out_cooldown

    customized_metric_specification {
      namespace   = var.queue_metric_namespace
      metric_name = var.queue_backlog_metric_name

      # Average e não Sum: o valor já vem dividido pelo número de tasks na
      # origem. Somar as amostras do minuto daria um número sem significado.
      statistic = "Average"

      dimensions {
        name  = "Environment"
        value = var.environment
      }

      dimensions {
        name  = "Service"
        value = "worker"
      }
    }
  }
}
