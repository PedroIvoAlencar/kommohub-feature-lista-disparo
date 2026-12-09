data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

data "aws_iam_policy_document" "assume_tasks" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }

    # Impede que outra conta use esta role via confused deputy.
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [data.aws_caller_identity.current.account_id]
    }
  }
}

# ================================================================== execution role
#
# Quem usa esta role é o AGENTE do ECS, antes de o container existir: puxar a
# imagem do ECR, criar o log stream e resolver os segredos que viram variável
# de ambiente. O código da aplicação nunca assume esta role.

resource "aws_iam_role" "execution" {
  name               = "${var.name_prefix}-ecs-execution"
  description        = "Role usada pelo agente do ECS para puxar imagem, escrever log e resolver segredos"
  assume_role_policy = data.aws_iam_policy_document.assume_tasks.json
}

resource "aws_iam_role_policy_attachment" "execution_managed" {
  role       = aws_iam_role.execution.name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

data "aws_iam_policy_document" "execution" {
  # Só os segredos deste ambiente, nominalmente. Nada de secretsmanager:* em "*".
  dynamic "statement" {
    for_each = length(var.secret_arns) > 0 ? [1] : []

    content {
      sid       = "LeSegredosDoAmbiente"
      effect    = "Allow"
      actions   = ["secretsmanager:GetSecretValue"]
      resources = var.secret_arns
    }
  }

  statement {
    sid       = "DecifraSegredosComACMKDeDados"
    effect    = "Allow"
    actions   = ["kms:Decrypt"]
    resources = [var.data_kms_key_arn]

    condition {
      test     = "StringEquals"
      variable = "kms:ViaService"
      values   = ["secretsmanager.${data.aws_region.current.name}.amazonaws.com"]
    }
  }
}

resource "aws_iam_role_policy" "execution" {
  name   = "kommohub-execution"
  role   = aws_iam_role.execution.id
  policy = data.aws_iam_policy_document.execution.json
}

# ================================================================== task role
#
# Esta é a identidade do processo Go em execução. O princípio aqui é literal:
# só o bucket de mídia, só a CMK de tenant, só os segredos deste ambiente, só o
# namespace de métrica da aplicação.

resource "aws_iam_role" "task" {
  name               = "${var.name_prefix}-ecs-task"
  description        = "Identidade da aplicação KommoHub em execução"
  assume_role_policy = data.aws_iam_policy_document.assume_tasks.json
}

data "aws_iam_policy_document" "task" {
  statement {
    sid    = "MidiaNoS3"
    effect = "Allow"

    actions = [
      "s3:GetObject",
      "s3:PutObject",
      "s3:DeleteObject",
      "s3:AbortMultipartUpload",
    ]

    resources = ["${var.media_bucket_arn}/*"]
  }

  statement {
    sid    = "ListaOBucketDeMidia"
    effect = "Allow"

    actions = [
      "s3:ListBucket",
      "s3:ListBucketMultipartUploads",
      "s3:GetBucketLocation",
    ]

    resources = [var.media_bucket_arn]
  }

  # A CMK de dados é necessária para ler e escrever objetos SSE-KMS no bucket
  # de mídia — sem isso o GetObject falha com AccessDenied vindo do KMS.
  statement {
    sid    = "CriptografiaDaMidia"
    effect = "Allow"

    actions = [
      "kms:Decrypt",
      "kms:GenerateDataKey",
    ]

    resources = [var.data_kms_key_arn]

    condition {
      test     = "StringEquals"
      variable = "kms:ViaService"
      values   = ["s3.${data.aws_region.current.name}.amazonaws.com"]
    }
  }

  # Envelope encryption dos segredos de tenant (§9 do plano). Encrypt e
  # GenerateDataKey para gravar um token novo; Decrypt para usá-lo.
  # Deliberadamente sem kms:CreateKey, kms:ScheduleKeyDeletion ou kms:*.
  statement {
    sid    = "EnvelopeEncryptionDeTenant"
    effect = "Allow"

    actions = [
      "kms:Encrypt",
      "kms:Decrypt",
      "kms:GenerateDataKey",
      "kms:DescribeKey",
    ]

    resources = [var.tenant_kms_key_arn]
  }

  # A aplicação relê segredos em runtime (rotação de chave da OpenAI sem
  # redeploy, por exemplo), então precisa da permissão além do execution role.
  dynamic "statement" {
    for_each = length(var.secret_arns) > 0 ? [1] : []

    content {
      sid       = "LeSegredosDoAmbiente"
      effect    = "Allow"
      actions   = ["secretsmanager:GetSecretValue"]
      resources = var.secret_arns
    }
  }

  # Métricas de negócio da §10 do plano: profundidade de fila, latência do
  # turno de IA, custo por conta. Restrito ao namespace da aplicação — sem a
  # condição, PutMetricData em "*" permitiria escrever em AWS/ECS e falsear
  # qualquer alarme.
  statement {
    sid       = "PublicaMetricasDeNegocio"
    effect    = "Allow"
    actions   = ["cloudwatch:PutMetricData"]
    resources = ["*"]

    condition {
      test     = "StringEquals"
      variable = "cloudwatch:namespace"
      values   = [var.queue_metric_namespace, "KommoHub/App"]
    }
  }

  statement {
    sid    = "EscreveNosProprioLogs"
    effect = "Allow"

    actions = [
      "logs:CreateLogStream",
      "logs:PutLogEvents",
    ]

    resources = [
      "${aws_cloudwatch_log_group.api.arn}:*",
      "${aws_cloudwatch_log_group.worker.arn}:*",
    ]
  }

  # ECS Exec. Sem estas quatro ações o `aws ecs execute-command` falha com uma
  # mensagem que não explica nada.
  dynamic "statement" {
    for_each = var.enable_execute_command ? [1] : []

    content {
      sid    = "ECSExec"
      effect = "Allow"

      actions = [
        "ssmmessages:CreateControlChannel",
        "ssmmessages:CreateDataChannel",
        "ssmmessages:OpenControlChannel",
        "ssmmessages:OpenDataChannel",
      ]

      resources = ["*"]
    }
  }
}

resource "aws_iam_role_policy" "task" {
  name   = "kommohub-task"
  role   = aws_iam_role.task.id
  policy = data.aws_iam_policy_document.task.json
}
