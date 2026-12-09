output "web_acl_arn" {
  description = "ARN do Web ACL."
  value       = aws_wafv2_web_acl.this.arn
}

output "web_acl_name" {
  description = "Nome do Web ACL — dimensão WebACL nas métricas do CloudWatch."
  value       = aws_wafv2_web_acl.this.name
}
