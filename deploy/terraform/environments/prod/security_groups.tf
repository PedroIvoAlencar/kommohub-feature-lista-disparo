# As regras que abrem RDS e Redis para as tasks moram aqui, no root, e não
# dentro dos módulos de dados. O motivo é uma dependência circular real:
#
#   modules/ecs precisa do ARN do segredo do RDS (DATABASE_URL) e do Redis
#     -> ecs depende de rds e redis
#   modules/rds precisaria do security group das tasks para liberar a 5432
#     -> rds dependeria de ecs
#
# O Terraform recusa o ciclo entre módulos. Extrair as duas regras para o root
# quebra o laço sem inventar um módulo artificial só para carregar um security
# group, e deixa explícito, num lugar só, quem pode falar com o quê.

resource "aws_vpc_security_group_ingress_rule" "rds_from_tasks" {
  security_group_id            = module.rds.security_group_id
  description                  = "PostgreSQL a partir das tasks do ECS"
  referenced_security_group_id = module.ecs.security_group_id
  from_port                    = 5432
  to_port                      = 5432
  ip_protocol                  = "tcp"
}

resource "aws_vpc_security_group_ingress_rule" "redis_from_tasks" {
  security_group_id            = module.redis.security_group_id
  description                  = "Redis a partir das tasks do ECS"
  referenced_security_group_id = module.ecs.security_group_id
  from_port                    = 6379
  to_port                      = 6379
  ip_protocol                  = "tcp"
}
