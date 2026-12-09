output "arn" {
  description = "ARN do load balancer — o WAF se associa a ele."
  value       = aws_lb.this.arn
}

output "arn_suffix" {
  description = "Sufixo do ARN, usado como dimensão LoadBalancer nas métricas do CloudWatch."
  value       = aws_lb.this.arn_suffix
}

output "dns_name" {
  description = "DNS do ALB. Alvo do registro ALIAS de api. no Route53."
  value       = aws_lb.this.dns_name
}

output "zone_id" {
  description = "Hosted zone do ALB, necessária para o registro ALIAS."
  value       = aws_lb.this.zone_id
}

output "security_group_id" {
  description = "Security group do ALB — é ele que o SG das tasks libera na entrada."
  value       = aws_security_group.alb.id
}

output "blue_target_group_arn" {
  description = "Target group que recebe tráfego hoje. É o que o serviço ECS registra."
  value       = aws_lb_target_group.api["blue"].arn
}

output "green_target_group_arn" {
  description = "Target group reserva do blue/green."
  value       = aws_lb_target_group.api["green"].arn
}

output "blue_target_group_name" {
  description = "Nome do target group azul — o CodeDeploy referencia por nome."
  value       = aws_lb_target_group.api["blue"].name
}

output "green_target_group_name" {
  description = "Nome do target group verde."
  value       = aws_lb_target_group.api["green"].name
}

output "blue_target_group_arn_suffix" {
  description = "Sufixo do ARN do target group azul, dimensão TargetGroup no CloudWatch."
  value       = aws_lb_target_group.api["blue"].arn_suffix
}

output "https_listener_arn" {
  description = "ARN do listener de produção (443)."
  value       = aws_lb_listener.https.arn
}

output "test_listener_arn" {
  description = "ARN do listener de teste do blue/green, ou vazio quando desligado."
  value       = var.enable_blue_green ? aws_lb_listener.test[0].arn : ""
}

output "autoscaling_resource_label" {
  description = <<-EOT
    Rótulo no formato app/<alb>/<id>/targetgroup/<tg>/<id>, exigido pela
    política de target tracking ALBRequestCountPerTarget do api.
  EOT
  value       = "${aws_lb.this.arn_suffix}/${aws_lb_target_group.api["blue"].arn_suffix}"
}
