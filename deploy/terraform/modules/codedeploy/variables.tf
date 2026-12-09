variable "name_prefix" {
  description = "Prefixo dos nomes da aplicação e do deployment group."
  type        = string
}

variable "ecs_cluster_name" {
  description = "Cluster ECS onde o serviço vive."
  type        = string
}

variable "ecs_service_name" {
  description = "Serviço ECS que será implantado em blue/green. Só o api — o worker não fica atrás de load balancer."
  type        = string
}

variable "prod_listener_arns" {
  description = "Listener(s) que servem o tráfego de produção. O CodeDeploy reescreve a ação padrão deles na troca."
  type        = list(string)
}

variable "test_listener_arns" {
  description = "Listener(s) de teste, apontando para o target group novo antes da troca."
  type        = list(string)
  default     = []
}

variable "blue_target_group_name" {
  description = "Nome do target group azul."
  type        = string
}

variable "green_target_group_name" {
  description = "Nome do target group verde."
  type        = string
}

variable "deployment_config_name" {
  description = <<-EOT
    Estratégia de troca de tráfego.

    CodeDeployDefault.ECSCanary10Percent5Minutes manda 10% do tráfego para a
    versão nova, espera 5 minutos observando os alarmes e só então move o
    resto. É o que dá sentido ao rollback automático: sem janela de observação,
    a troca acontece rápido demais para um alarme de 5 minutos reagir.
  EOT
  type        = string
  default     = "CodeDeployDefault.ECSCanary10Percent5Minutes"
}

variable "termination_wait_minutes" {
  description = "Minutos que as tasks antigas continuam de pé depois da troca. É a janela de rollback instantâneo — vale manter generosa."
  type        = number
  default     = 15
}

variable "deployment_ready_timeout_minutes" {
  description = "Minutos aguardando a frota verde ficar pronta antes de seguir sozinho."
  type        = number
  default     = 60
}

variable "alarm_names" {
  description = "Alarmes do CloudWatch que abortam e revertem o deploy se dispararem durante a janela de observação."
  type        = list(string)
  default     = []
}
