variable "name_prefix" {
  description = "Prefixo dos nomes do cluster, serviços, roles e log groups."
  type        = string
}

variable "environment" {
  description = "Nome do ambiente (staging | prod). Vai para APP_ENV e para as dimensões das métricas."
  type        = string
}

variable "vpc_id" {
  description = "VPC das tasks."
  type        = string
}

variable "private_subnet_ids" {
  description = "Subnets privadas onde as tasks recebem ENI. Sem IP público — a saída é pelo NAT."
  type        = list(string)
}

variable "alb_security_group_id" {
  description = "Security group do ALB, única origem autorizada na porta do container."
  type        = string
}

variable "target_group_arn" {
  description = "Target group onde o serviço api se registra."
  type        = string
}

variable "image" {
  description = "Imagem completa com tag (ex.: 123.dkr.ecr.sa-east-1.amazonaws.com/kommohub:abc1234). A MESMA para api e worker."
  type        = string
}

variable "container_port" {
  description = "Porta HTTP do api dentro do container."
  type        = number
  default     = 8080
}

variable "cpu_architecture" {
  description = "X86_64 ou ARM64. O runner do GitHub Actions é amd64; migrar para ARM64 (Graviton) corta ~20% do custo do Fargate mas exige build multiarch."
  type        = string
  default     = "X86_64"

  validation {
    condition     = contains(["X86_64", "ARM64"], var.cpu_architecture)
    error_message = "cpu_architecture precisa ser X86_64 ou ARM64."
  }
}

# ------------------------------------------------------------------ dimensionamento

variable "api_cpu" {
  description = "Unidades de CPU do api. 512 = 0,5 vCPU (§8 do plano)."
  type        = number
  default     = 512
}

variable "api_memory" {
  description = "Memória do api em MiB. 1024 = 1 GB."
  type        = number
  default     = 1024
}

variable "api_desired_count" {
  description = "Tasks do api no estado inicial. Duas, para sobreviver à perda de uma AZ."
  type        = number
  default     = 2
}

variable "api_min_capacity" {
  description = "Piso do autoscaling do api."
  type        = number
  default     = 2
}

variable "api_max_capacity" {
  description = "Teto do autoscaling do api."
  type        = number
  default     = 8
}

variable "worker_cpu" {
  description = "Unidades de CPU do worker. 1024 = 1 vCPU (§8 do plano)."
  type        = number
  default     = 1024
}

variable "worker_memory" {
  description = "Memória do worker em MiB. 2048 = 2 GB."
  type        = number
  default     = 2048
}

variable "worker_desired_count" {
  description = "Tasks do worker no estado inicial."
  type        = number
  default     = 2
}

variable "worker_min_capacity" {
  description = "Piso do autoscaling do worker. Não use 0: o scheduler do asynq (cadências, digest, periódicos) precisa de alguém rodando."
  type        = number
  default     = 2
}

variable "worker_max_capacity" {
  description = "Teto do autoscaling do worker."
  type        = number
  default     = 10
}

variable "api_capacity_provider" {
  description = "FARGATE ou FARGATE_SPOT para o api. Spot no api significa aceitar reciclagem de task com 2 minutos de aviso — tolerável só em staging."
  type        = string
  default     = "FARGATE"
}

variable "worker_capacity_provider" {
  description = "FARGATE ou FARGATE_SPOT para o worker. Jobs do asynq têm retry, então Spot é mais defensável aqui."
  type        = string
  default     = "FARGATE"
}

# ------------------------------------------------------------------ autoscaling

variable "api_cpu_target" {
  description = "Alvo de CPU média do serviço api, em porcento."
  type        = number
  default     = 60
}

variable "api_requests_per_target" {
  description = <<-EOT
    Alvo de requisições por task por minuto (ALBRequestCountPerTarget).

    Cuidado ao calibrar: uma conexão SSE conta como UMA requisição, mas ocupa a
    task por horas. Se o inbox tiver muitos operadores conectados, esta métrica
    subestima a carga real e o gargalo vai ser file descriptor e memória, não
    contagem de requisições. Acompanhe junto com a política de CPU.
  EOT
  type        = number
  default     = 3000
}

variable "alb_resource_label" {
  description = "Rótulo app/<alb>/<id>/targetgroup/<tg>/<id> exigido pela política ALBRequestCountPerTarget."
  type        = string
}

variable "worker_cpu_target" {
  description = "Alvo de CPU média do serviço worker."
  type        = number
  default     = 65
}

variable "queue_metric_namespace" {
  description = "Namespace CloudWatch onde a aplicação publica as métricas de fila."
  type        = string
  default     = "KommoHub/Queue"
}

variable "queue_backlog_metric_name" {
  description = <<-EOT
    Nome da métrica custom de backlog por task usada no target tracking.

    IMPORTANTE — quem publica esta métrica é a APLICAÇÃO, não o Terraform.
    O worker do KommoHub roda um coletor periódico que consulta o asynq
    (`asynq.Inspector.Queues()`), soma pending + scheduled + retry e publica em
    PutMetricData duas séries no namespace acima:

      QueueDepth          — profundidade absoluta da fila (alimenta o alarme)
      QueueBacklogPerTask — a mesma profundidade dividida pelo número de tasks
                            do serviço worker (alimenta o autoscaling)

    O target tracking precisa de uma métrica que NÃO cresça com a quantidade de
    tasks; por isso a divisão é feita na origem. As dimensões devem ser
    exatamente Environment=<environment> e Service=worker, senão a política
    não encontra a série e o autoscaling fica inerte sem avisar.

    Enquanto o coletor não existir (fases 0-1 do plano), o serviço apenas não
    escala por fila — o alarme correspondente fica em INSUFFICIENT_DATA.
  EOT
  type        = string
  default     = "QueueBacklogPerTask"
}

variable "worker_queue_backlog_target" {
  description = <<-EOT
    Alvo de jobs pendentes por task do worker.

    Com 30 = uma task para cada 30 jobs na fila. Um turno de IA leva algo entre
    2 e 10 segundos (chamada da OpenAI mais tool calls no Kommo), então 30 jobs
    por task é aproximadamente 5 minutos de backlog antes de escalar.
  EOT
  type        = number
  default     = 30
}

variable "scale_in_cooldown" {
  description = "Segundos antes de reduzir de novo. Alto de propósito: tirar worker no meio de um turno de IA custa retry."
  type        = number
  default     = 300
}

variable "scale_out_cooldown" {
  description = "Segundos antes de aumentar de novo. Baixo para reagir a pico de webhook."
  type        = number
  default     = 60
}

# ------------------------------------------------------------------ deploy

variable "deployment_controller" {
  description = "ECS (rolling update, usado em staging) ou CODE_DEPLOY (blue/green, usado em prod)."
  type        = string
  default     = "ECS"

  validation {
    condition     = contains(["ECS", "CODE_DEPLOY"], var.deployment_controller)
    error_message = "deployment_controller precisa ser ECS ou CODE_DEPLOY."
  }
}

variable "enable_execute_command" {
  description = "Habilita `aws ecs execute-command`. Útil para depurar, mas dá shell na task — em prod, ligue só durante um incidente."
  type        = bool
  default     = false
}

variable "health_check_grace_period" {
  description = "Segundos que o ALB espera antes de contar falha de health check numa task nova. Cobre a conexão inicial com Postgres e Redis."
  type        = number
  default     = 60
}

# ------------------------------------------------------------------ logs

variable "log_retention_days" {
  description = "Retenção dos log groups das tasks. 30 dias em staging, 90 em prod para dar lastro a investigação de incidente."
  type        = number
  default     = 30
}

variable "container_insights" {
  description = "enabled | enhanced | disabled. \"enhanced\" dá métricas por task e por container, e cobra por métrica publicada."
  type        = string
  default     = "enabled"

  validation {
    condition     = contains(["enabled", "enhanced", "disabled"], var.container_insights)
    error_message = "container_insights precisa ser enabled, enhanced ou disabled."
  }
}

# ------------------------------------------------------------------ config da app

variable "environment_variables" {
  description = "Variáveis de ambiente não sensíveis, iguais para api e worker."
  type        = map(string)
  default     = {}
}

variable "secret_references" {
  description = "Segredos injetados pelo ECS: nome da variável de ambiente -> ARN do Secrets Manager (com sufixo :chave:: quando for JSON)."
  type        = map(string)
  default     = {}
}

variable "secret_arns" {
  description = "ARNs base dos segredos, sem sufixo de chave. É o que entra na policy de leitura do execution role."
  type        = list(string)
  default     = []
}

variable "tenant_kms_key_arn" {
  description = "CMK de envelope encryption dos segredos de tenant. O task role recebe Encrypt/Decrypt/GenerateDataKey só nela."
  type        = string
}

variable "data_kms_key_arn" {
  description = "CMK de dados. O execution role precisa de Decrypt para ler os segredos; o task role, para ler e escrever mídia no S3."
  type        = string
}

variable "media_bucket_arn" {
  description = "ARN do bucket de mídia. O task role recebe acesso a este bucket e a nenhum outro."
  type        = string
}
