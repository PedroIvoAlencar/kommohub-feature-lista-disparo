output "application_name" {
  description = "Nome da aplicação CodeDeploy — entrada do workflow de deploy em prod."
  value       = aws_codedeploy_app.this.name
}

output "deployment_group_name" {
  description = "Nome do deployment group."
  value       = aws_codedeploy_deployment_group.this.deployment_group_name
}

output "service_role_arn" {
  description = "ARN da role do CodeDeploy."
  value       = aws_iam_role.this.arn
}
