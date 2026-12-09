resource "aws_security_group" "alb" {
  name        = "${var.name_prefix}-alb"
  description = "Entrada pública do KommoHub — HTTPS e o redirect de HTTP"
  vpc_id      = var.vpc_id

  tags = {
    Name = "${var.name_prefix}-alb"
  }
}

resource "aws_vpc_security_group_ingress_rule" "https" {
  count = length(var.ingress_cidr_blocks)

  security_group_id = aws_security_group.alb.id
  description       = "HTTPS"
  cidr_ipv4         = var.ingress_cidr_blocks[count.index]
  from_port         = 443
  to_port           = 443
  ip_protocol       = "tcp"
}

resource "aws_vpc_security_group_ingress_rule" "http" {
  count = length(var.ingress_cidr_blocks)

  security_group_id = aws_security_group.alb.id
  description       = "HTTP — só para responder o redirect 301 para HTTPS"
  cidr_ipv4         = var.ingress_cidr_blocks[count.index]
  from_port         = 80
  to_port           = 80
  ip_protocol       = "tcp"
}

resource "aws_vpc_security_group_ingress_rule" "test_listener" {
  count = var.enable_blue_green ? length(var.ingress_cidr_blocks) : 0

  security_group_id = aws_security_group.alb.id
  description       = "Listener de teste do CodeDeploy blue/green"
  cidr_ipv4         = var.ingress_cidr_blocks[count.index]
  from_port         = var.test_listener_port
  to_port           = var.test_listener_port
  ip_protocol       = "tcp"
}

resource "aws_vpc_security_group_egress_rule" "all" {
  security_group_id = aws_security_group.alb.id
  description       = "Saída para os targets nas subnets privadas"
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
}

# ------------------------------------------------------------------ load balancer

resource "aws_lb" "this" {
  name               = "${var.name_prefix}-alb"
  load_balancer_type = "application"
  internal           = false
  subnets            = var.public_subnet_ids
  security_groups    = [aws_security_group.alb.id]

  # Ver a descrição da variável: o SSE do inbox depende deste valor.
  idle_timeout = var.idle_timeout

  enable_http2               = true
  drop_invalid_header_fields = true
  enable_deletion_protection = var.enable_deletion_protection

  dynamic "access_logs" {
    for_each = var.access_logs_bucket == "" ? [] : [1]

    content {
      bucket  = var.access_logs_bucket
      prefix  = var.name_prefix
      enabled = true
    }
  }

  tags = {
    Name = "${var.name_prefix}-alb"
  }
}

# ------------------------------------------------------------------ target groups
#
# Dois target groups sempre: o azul recebe o tráfego, o verde fica ocioso
# esperando o próximo deploy. Em staging o CodeDeploy não entra em cena e o
# verde simplesmente não é usado — target group vazio não custa nada, e manter
# a mesma forma nos dois ambientes evita que prod seja o primeiro lugar onde a
# topologia é exercitada.

locals {
  target_groups = ["blue", "green"]
}

resource "aws_lb_target_group" "api" {
  for_each = toset(local.target_groups)

  name        = "${var.name_prefix}-api-${each.key}"
  port        = var.container_port
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = var.vpc_id

  deregistration_delay = var.deregistration_delay

  # Conexões SSE ficam abertas por horas. Com round robin, um target que
  # subiu depois nunca alcança os outros em número de conexões vivas;
  # least_outstanding_requests manda a próxima conexão para quem tem menos
  # requisições em voo, que é exatamente a métrica certa aqui.
  load_balancing_algorithm_type = "least_outstanding_requests"

  health_check {
    enabled             = true
    path                = var.health_check_path
    protocol            = "HTTP"
    matcher             = "200"
    interval            = 15
    timeout             = 5
    healthy_threshold   = 2
    unhealthy_threshold = 3
  }

  # Sem stickiness: a §8 do plano registra que SSE tolera reconexão, e o
  # estado de conversa vive no Postgres e no Redis, nunca na task.
  stickiness {
    enabled = false
    type    = "lb_cookie"
  }

  tags = {
    Name = "${var.name_prefix}-api-${each.key}"
  }

  # Sem create_before_destroy de propósito: o nome é fixo, e o Terraform
  # recusaria criar o substituto antes de apagar o original ("duplicate target
  # group name"). Trocar porta ou protocolo exige, portanto, uma migração em
  # dois passos — criar o novo target group à mão, mover o listener, e só então
  # aplicar. É raro e vale a previsibilidade do nome.
}

# ------------------------------------------------------------------ listeners

resource "aws_lb_listener" "http" {
  load_balancer_arn = aws_lb.this.arn
  port              = 80
  protocol          = "HTTP"

  default_action {
    type = "redirect"

    redirect {
      port        = "443"
      protocol    = "HTTPS"
      status_code = "HTTP_301"
    }
  }
}

resource "aws_lb_listener" "https" {
  load_balancer_arn = aws_lb.this.arn
  port              = 443
  protocol          = "HTTPS"
  ssl_policy        = var.ssl_policy
  certificate_arn   = var.certificate_arn

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.api["blue"].arn
  }

  # No blue/green é o CodeDeploy que reescreve a default_action para apontar
  # ao target group verde. Sem este ignore_changes, o próximo `terraform apply`
  # devolveria o tráfego para o azul — desfazendo o deploy silenciosamente.
  lifecycle {
    ignore_changes = [default_action]
  }
}

resource "aws_lb_listener_certificate" "extra" {
  count = length(var.extra_certificate_arns)

  listener_arn    = aws_lb_listener.https.arn
  certificate_arn = var.extra_certificate_arns[count.index]
}

# Listener de teste: o CodeDeploy aponta este para o target group novo e roda
# os hooks de validação antes de mover o tráfego de produção.
resource "aws_lb_listener" "test" {
  count = var.enable_blue_green ? 1 : 0

  load_balancer_arn = aws_lb.this.arn
  port              = var.test_listener_port
  protocol          = "HTTPS"
  ssl_policy        = var.ssl_policy
  certificate_arn   = var.certificate_arn

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.api["green"].arn
  }

  lifecycle {
    ignore_changes = [default_action]
  }
}
