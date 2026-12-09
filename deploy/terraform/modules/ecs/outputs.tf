output "cluster_name" {
  description = "Nome do cluster ECS."
  value       = aws_ecs_cluster.this.name
}

output "cluster_arn" {
  description = "ARN do cluster."
  value       = aws_ecs_cluster.this.arn
}

output "api_service_name" {
  description = "Nome do serviço api — usado no `aws ecs update-service` do deploy."
  value       = aws_ecs_service.api.name
}

output "worker_service_name" {
  description = "Nome do serviço worker."
  value       = aws_ecs_service.worker.name
}

output "api_task_definition_family" {
  description = "Família da task definition do api. O CI baixa a revisão atual, troca a imagem e registra uma nova."
  value       = aws_ecs_task_definition.api.family
}

output "worker_task_definition_family" {
  description = "Família da task definition do worker."
  value       = aws_ecs_task_definition.worker.family
}

output "api_task_definition_arn" {
  description = "ARN da revisão do api criada pelo Terraform. É o que o pipeline manda o serviço rodar."
  value       = aws_ecs_task_definition.api.arn
}

output "worker_task_definition_arn" {
  description = "ARN da revisão do worker criada pelo Terraform."
  value       = aws_ecs_task_definition.worker.arn
}

output "security_group_id" {
  description = "Security group das tasks — RDS e Redis liberam a entrada a partir dele."
  value       = aws_security_group.tasks.id
}

output "task_role_arn" {
  description = "ARN do task role (identidade da aplicação em execução)."
  value       = aws_iam_role.task.arn
}

output "execution_role_arn" {
  description = "ARN do execution role (identidade do agente do ECS)."
  value       = aws_iam_role.execution.arn
}

output "api_log_group_name" {
  description = "Log group do api."
  value       = aws_cloudwatch_log_group.api.name
}

output "worker_log_group_name" {
  description = "Log group do worker."
  value       = aws_cloudwatch_log_group.worker.name
}
