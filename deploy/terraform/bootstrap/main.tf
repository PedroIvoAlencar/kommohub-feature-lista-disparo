# Bootstrap: o que precisa existir ANTES de qualquer `terraform init` dos
# ambientes. Roda uma vez, com credenciais de administrador na mão, e depois
# quase nunca mais.

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project     = var.project
      Environment = "shared"
      ManagedBy   = "terraform"
      Component   = "bootstrap"
    }
  }
}

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

# ================================================================== state

resource "aws_s3_bucket" "state" {
  bucket = var.state_bucket_name

  tags = {
    Name = var.state_bucket_name
  }

  # O state é a memória de toda a infraestrutura. Apagar por engano é o pior
  # acidente possível neste repositório.
  lifecycle {
    prevent_destroy = true
  }
}

resource "aws_s3_bucket_versioning" "state" {
  bucket = aws_s3_bucket.state.id

  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "state" {
  bucket = aws_s3_bucket.state.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }

    bucket_key_enabled = true
  }
}

resource "aws_s3_bucket_public_access_block" "state" {
  bucket = aws_s3_bucket.state.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "state" {
  bucket = aws_s3_bucket.state.id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "state" {
  bucket = aws_s3_bucket.state.id

  rule {
    id     = "expira-versoes-antigas"
    status = "Enabled"

    filter {}

    noncurrent_version_expiration {
      noncurrent_days = var.state_noncurrent_version_expiration_days
    }

    abort_incomplete_multipart_upload {
      days_after_initiation = 7
    }
  }
}

data "aws_iam_policy_document" "state" {
  statement {
    sid       = "NegaTrafegoSemTLS"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]

    principals {
      type        = "*"
      identifiers = ["*"]
    }

    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "state" {
  bucket = aws_s3_bucket.state.id
  policy = data.aws_iam_policy_document.state.json

  depends_on = [aws_s3_bucket_public_access_block.state]
}

# ================================================================== lock

# O Terraform 1.11+ também sabe travar direto no S3 (`use_lockfile = true`).
# Mantemos o DynamoDB porque é o que funciona em qualquer versão e porque a
# tabela custa praticamente nada em modo sob demanda. Quando todo mundo estiver
# em 1.11+, dá para trocar e destruir esta tabela.
resource "aws_dynamodb_table" "lock" {
  name         = var.lock_table_name
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "LockID"

  attribute {
    name = "LockID"
    type = "S"
  }

  server_side_encryption {
    enabled = true
  }

  point_in_time_recovery {
    enabled = true
  }

  tags = {
    Name = var.lock_table_name
  }

  lifecycle {
    prevent_destroy = true
  }
}

# ================================================================== ECR
#
# O repositório de imagens é COMPARTILHADO entre staging e prod, e por isso
# mora aqui e não nos roots de ambiente.
#
# O motivo é a promoção: a §8 do plano manda uma imagem única taguada pelo SHA
# do commit, e o workflow de prod recebe justamente uma tag como input. Se cada
# ambiente tivesse o próprio repositório, promover exigiria copiar camadas
# entre registries — e "o mesmo bit que passou em staging" deixaria de ser
# verificável por digest. Com um repositório só, prod referencia exatamente o
# artefato que staging exercitou.
#
# A consequência é a ordem de execução: bootstrap primeiro, sempre. Os roots de
# ambiente leem este repositório por data source e falham cedo, com mensagem
# clara, se ele não existir.

module "ecr" {
  source = "../modules/ecr"

  repository_name  = var.ecr_repository_name
  keep_last_images = var.ecr_keep_last_images
  force_delete     = false
}

# ================================================================== OIDC

# Federação com o GitHub Actions: nenhuma chave de acesso estática existe neste
# projeto. O runner troca o token OIDC do job por credenciais temporárias, e a
# condição de `sub` no trust é o que impede outro repositório — ou outro branch
# do mesmo repositório — de assumir a role.
resource "aws_iam_openid_connect_provider" "github" {
  count = var.create_github_oidc ? 1 : 0

  url             = "https://token.actions.githubusercontent.com"
  client_id_list  = ["sts.amazonaws.com"]
  thumbprint_list = ["6938fd4d98bab03faadb97b34396831e3780aea1"]

  tags = {
    Name = "github-actions"
  }
}

locals {
  oidc_provider_arn = var.create_github_oidc ? aws_iam_openid_connect_provider.github[0].arn : ""
}

data "aws_iam_policy_document" "assume_staging" {
  count = var.create_github_oidc ? 1 : 0

  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]

    principals {
      type        = "Federated"
      identifiers = [local.oidc_provider_arn]
    }

    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }

    # Só o branch de deploy, e só via o Environment de staging.
    condition {
      test     = "StringLike"
      variable = "token.actions.githubusercontent.com:sub"

      values = [
        "repo:${var.github_repository}:ref:refs/heads/${var.staging_deploy_branch}",
        "repo:${var.github_repository}:environment:staging",
      ]
    }
  }
}

resource "aws_iam_role" "staging_deploy" {
  count = var.create_github_oidc ? 1 : 0

  name                 = "${var.project}-gha-deploy-staging"
  description          = "Role assumida pelo GitHub Actions para aplicar o Terraform de staging"
  assume_role_policy   = data.aws_iam_policy_document.assume_staging[0].json
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "staging_deploy" {
  count = var.create_github_oidc ? length(var.deploy_policy_arns) : 0

  role       = aws_iam_role.staging_deploy[0].name
  policy_arn = var.deploy_policy_arns[count.index]
}

data "aws_iam_policy_document" "assume_prod" {
  count = var.create_github_oidc ? 1 : 0

  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]

    principals {
      type        = "Federated"
      identifiers = [local.oidc_provider_arn]
    }

    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }

    # StringEquals, não StringLike: o subject de prod é exato.
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:sub"
      values   = ["repo:${var.github_repository}:environment:${var.prod_environment_name}"]
    }
  }
}

resource "aws_iam_role" "prod_deploy" {
  count = var.create_github_oidc ? 1 : 0

  name                 = "${var.project}-gha-deploy-prod"
  description          = "Role assumida pelo GitHub Actions no deploy de produção, só via o Environment aprovado"
  assume_role_policy   = data.aws_iam_policy_document.assume_prod[0].json
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "prod_deploy" {
  count = var.create_github_oidc ? length(var.deploy_policy_arns) : 0

  role       = aws_iam_role.prod_deploy[0].name
  policy_arn = var.deploy_policy_arns[count.index]
}

# ------------------------------------------------------------------ plan

# Role somente-leitura para o `terraform validate`/`plan` em pull request.
# Separada de propósito: PR pode vir de fork, e um plan não precisa de poder
# de escrita em nada além do lock.
data "aws_iam_policy_document" "assume_plan" {
  count = var.create_github_oidc && var.create_plan_role ? 1 : 0

  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]

    principals {
      type        = "Federated"
      identifiers = [local.oidc_provider_arn]
    }

    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }

    condition {
      test     = "StringLike"
      variable = "token.actions.githubusercontent.com:sub"
      values   = ["repo:${var.github_repository}:pull_request"]
    }
  }
}

resource "aws_iam_role" "plan" {
  count = var.create_github_oidc && var.create_plan_role ? 1 : 0

  name                 = "${var.project}-gha-plan"
  description          = "Role somente-leitura para terraform plan em pull request"
  assume_role_policy   = data.aws_iam_policy_document.assume_plan[0].json
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "plan_readonly" {
  count = var.create_github_oidc && var.create_plan_role ? 1 : 0

  role       = aws_iam_role.plan[0].name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/ReadOnlyAccess"
}

data "aws_iam_policy_document" "plan_state" {
  count = var.create_github_oidc && var.create_plan_role ? 1 : 0

  statement {
    sid       = "LeEscreveState"
    effect    = "Allow"
    actions   = ["s3:GetObject", "s3:PutObject", "s3:ListBucket"]
    resources = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]
  }

  statement {
    sid    = "UsaOLock"
    effect = "Allow"

    actions = [
      "dynamodb:GetItem",
      "dynamodb:PutItem",
      "dynamodb:DeleteItem",
    ]

    resources = [aws_dynamodb_table.lock.arn]
  }
}

resource "aws_iam_role_policy" "plan_state" {
  count = var.create_github_oidc && var.create_plan_role ? 1 : 0

  name   = "state-access"
  role   = aws_iam_role.plan[0].id
  policy = data.aws_iam_policy_document.plan_state[0].json
}
