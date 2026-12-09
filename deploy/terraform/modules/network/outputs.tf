output "vpc_id" {
  description = "ID da VPC."
  value       = aws_vpc.this.id
}

output "vpc_cidr_block" {
  description = "CIDR da VPC — usado nas regras de security group que liberam tráfego interno."
  value       = aws_vpc.this.cidr_block
}

output "public_subnet_ids" {
  description = "IDs das subnets públicas (ALB e NAT)."
  value       = aws_subnet.public[*].id
}

output "private_subnet_ids" {
  description = "IDs das subnets privadas (ECS, RDS, ElastiCache)."
  value       = aws_subnet.private[*].id
}

output "availability_zones" {
  description = "AZs efetivamente usadas."
  value       = var.availability_zones
}

output "nat_gateway_public_ips" {
  description = "IPs públicos de saída. Necessários para liberar em allowlist de parceiros (uazapi, Kommo)."
  value       = aws_eip.nat[*].public_ip
}
