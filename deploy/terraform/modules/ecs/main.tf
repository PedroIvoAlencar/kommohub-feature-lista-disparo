data "aws_region" "current" {}

locals {
  # A imagem é uma só (§7 do plano). O Dockerfile define ENTRYPOINT ["/api"],
  # então trocar apenas `command` faria o container executar `/api /worker`.
  # O que muda entre os dois serviços é o entryPoint.
  api_entrypoint    = ["/api"]
  worker_entrypoint = ["/worker"]

  base_environment = merge(
    {
      APP_ENV                = var.environment
      HTTP_ADDR              = ":${var.container_port}"
      AWS_REGION             = data.aws_region.current.name
      QUEUE_METRIC_NAMESPACE = var.queue_metric_namespace
      KMS_TENANT_KEY_ID      = var.tenant_kms_key_arn
    },
    var.environment_variables,
  )

  # sort() nas chaves porque o ECS compara a definição inteira: ordem instável
  # geraria uma revisão nova de task definition a cada plan.
  container_environment = [
    for k in sort(keys(local.base_environment)) : {
      name  = k
      value = local.base_environment[k]
    }
  ]

  container_secrets = [
    for k in sort(keys(var.secret_references)) : {
      name      = k
      valueFrom = var.secret_references[k]
    }
  ]
}

resource "aws_ecs_cluster" "this" {
  name = var.name_prefix

  # "enhanced" traria métricas por task e por container, mas cobra por métrica
  # publicada; com 4-10 tasks o salto de custo não se paga ainda.
  setting {
    name  = "containerInsights"
    value = var.container_insights
  }

  tags = {
    Name = var.name_prefix
  }
}

resource "aws_ecs_cluster_capacity_providers" "this" {
  cluster_name       = aws_ecs_cluster.this.name
  capacity_providers = ["FARGATE", "FARGATE_SPOT"]

  default_capacity_provider_strategy {
    capacity_provider = "FARGATE"
    weight            = 1
    base              = 0
  }
}

# ------------------------------------------------------------------ rede

# Um security group para os dois serviços. O worker não recebe tráfego de
# entrada na prática — o ALB nunca o tem como target —, e compartilhar o SG
# simplifica as regras do RDS e do Redis, que precisam liberar os dois.
resource "aws_security_group" "tasks" {
  name        = "${var.name_prefix}-tasks"
  description = "Tasks do ECS (api e worker) do KommoHub"
  vpc_id      = var.vpc_id

  tags = {
    Name = "${var.name_prefix}-tasks"
  }
}

resource "aws_vpc_security_group_ingress_rule" "from_alb" {
  security_group_id            = aws_security_group.tasks.id
  description                  = "HTTP vindo exclusivamente do ALB"
  referenced_security_group_id = var.alb_security_group_id
  from_port                    = var.container_port
  to_port                      = var.container_port
  ip_protocol                  = "tcp"
}

# Saída aberta: as tasks precisam alcançar Kommo, uazapi e OpenAI, que não
# publicam faixas de IP estáveis.
resource "aws_vpc_security_group_egress_rule" "all" {
  security_group_id = aws_security_group.tasks.id
  description       = "Saída para AWS, Kommo, uazapi e OpenAI"
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
}

# ------------------------------------------------------------------ logs

resource "aws_cloudwatch_log_group" "api" {
  name              = "/ecs/${var.name_prefix}/api"
  retention_in_days = var.log_retention_days

  tags = {
    Name = "${var.name_prefix}-api"
  }
}

resource "aws_cloudwatch_log_group" "worker" {
  name              = "/ecs/${var.name_prefix}/worker"
  retention_in_days = var.log_retention_days

  tags = {
    Name = "${var.name_prefix}-worker"
  }
}

# ------------------------------------------------------------------ task definitions

resource "aws_ecs_task_definition" "api" {
  family                   = "${var.name_prefix}-api"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.api_cpu
  memory                   = var.api_memory
  execution_role_arn       = aws_iam_role.execution.arn
  task_role_arn            = aws_iam_role.task.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = var.cpu_architecture
  }

  container_definitions = jsonencode([
    {
      name       = "api"
      image      = var.image
      essential  = true
      entryPoint = local.api_entrypoint

      portMappings = [
        {
          containerPort = var.container_port
          protocol      = "tcp"
          name          = "http"
        },
      ]

      environment = local.container_environment
      secrets     = local.container_secrets

      # Sem healthCheck de container: a imagem final é distroless/static, não
      # tem shell nem curl, então CMD-SHELL não roda. Quem decide se a task
      # está viva é o health check do ALB em /healthz.

      # Tempo para o servidor fechar as conexões SSE e terminar as requisições
      # em voo antes do SIGKILL. 120s é o máximo aceito pelo Fargate.
      stopTimeout = 120

      linuxParameters = {
        initProcessEnabled = true
      }

      ulimits = [
        {
          name      = "nofile"
          softLimit = 65536
          hardLimit = 65536
        },
      ]

      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.api.name
          "awslogs-region"        = data.aws_region.current.name
          "awslogs-stream-prefix" = "api"
        }
      }
    },
  ])

  tags = {
    Name = "${var.name_prefix}-api"
  }
}

resource "aws_ecs_task_definition" "worker" {
  family                   = "${var.name_prefix}-worker"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.worker_cpu
  memory                   = var.worker_memory
  execution_role_arn       = aws_iam_role.execution.arn
  task_role_arn            = aws_iam_role.task.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = var.cpu_architecture
  }

  container_definitions = jsonencode([
    {
      name       = "worker"
      image      = var.image
      essential  = true
      entryPoint = local.worker_entrypoint

      environment = local.container_environment
      secrets     = local.container_secrets

      # O worker roda as migrations no boot (§4.1 do plano) e só então começa a
      # consumir a fila. Isso significa que uma migration longa atrasa a
      # primeira task a ficar saudável — previsto, e o motivo de o worker não
      # ter health check por porta.

      # Drenagem: o asynq precisa terminar o turno de IA em execução antes de
      # devolver o job para a fila. 120s cobre o pior caso de uma chamada de
      # LLM com tool calls encadeadas.
      stopTimeout = 120

      linuxParameters = {
        initProcessEnabled = true
      }

      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.worker.name
          "awslogs-region"        = data.aws_region.current.name
          "awslogs-stream-prefix" = "worker"
        }
      }
    },
  ])

  tags = {
    Name = "${var.name_prefix}-worker"
  }
}

# ------------------------------------------------------------------ serviços

resource "aws_ecs_service" "api" {
  name            = "${var.name_prefix}-api"
  cluster         = aws_ecs_cluster.this.id
  task_definition = aws_ecs_task_definition.api.arn
  desired_count   = var.api_desired_count

  capacity_provider_strategy {
    capacity_provider = var.api_capacity_provider
    weight            = 100
    base              = 0
  }

  network_configuration {
    subnets          = var.private_subnet_ids
    security_groups  = [aws_security_group.tasks.id]
    assign_public_ip = false
  }

  load_balancer {
    target_group_arn = var.target_group_arn
    container_name   = "api"
    container_port   = var.container_port
  }

  health_check_grace_period_seconds = var.health_check_grace_period
  enable_execute_command            = var.enable_execute_command
  propagate_tags                    = "SERVICE"

  deployment_controller {
    type = var.deployment_controller
  }

  # Rolling update: 200% permite subir a task nova antes de derrubar a velha,
  # e o circuit breaker desfaz o deploy sozinho se as tasks novas não ficarem
  # saudáveis. Nada disso vale no CODE_DEPLOY, onde quem orquestra é ele.
  deployment_maximum_percent         = var.deployment_controller == "ECS" ? 200 : null
  deployment_minimum_healthy_percent = var.deployment_controller == "ECS" ? 100 : null

  dynamic "deployment_circuit_breaker" {
    for_each = var.deployment_controller == "ECS" ? [1] : []

    content {
      enable   = true
      rollback = true
    }
  }

  tags = {
    Name = "${var.name_prefix}-api"
  }

  lifecycle {
    # desired_count é do autoscaling; task_definition é do pipeline de deploy.
    # O Terraform cria a forma; quem move o número é outro.
    ignore_changes = [desired_count, task_definition]
  }

  depends_on = [aws_iam_role_policy.execution, aws_iam_role_policy.task]
}

resource "aws_ecs_service" "worker" {
  name            = "${var.name_prefix}-worker"
  cluster         = aws_ecs_cluster.this.id
  task_definition = aws_ecs_task_definition.worker.arn
  desired_count   = var.worker_desired_count

  capacity_provider_strategy {
    capacity_provider = var.worker_capacity_provider
    weight            = 100
    base              = 0
  }

  network_configuration {
    subnets          = var.private_subnet_ids
    security_groups  = [aws_security_group.tasks.id]
    assign_public_ip = false
  }

  enable_execute_command = var.enable_execute_command
  propagate_tags         = "SERVICE"

  # O worker não fica atrás de load balancer, então nunca entra em blue/green:
  # o controlador é sempre o do próprio ECS.
  deployment_controller {
    type = "ECS"
  }

  deployment_maximum_percent         = 200
  deployment_minimum_healthy_percent = 100

  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  tags = {
    Name = "${var.name_prefix}-worker"
  }

  lifecycle {
    ignore_changes = [desired_count, task_definition]
  }

  depends_on = [aws_iam_role_policy.execution, aws_iam_role_policy.task]
}
