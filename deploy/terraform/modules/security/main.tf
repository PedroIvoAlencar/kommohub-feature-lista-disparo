# Duas CMKs, com propósitos deliberadamente separados:
#
#   tenant -> só o envelope encryption dos segredos de cada conta (§9 do plano).
#             A aplicação pede uma data key ao KMS, cifra o token do Kommo /
#             uazapi / OpenAI com ela em AES-GCM e guarda a DEK cifrada junto
#             do ciphertext. O KMS nunca vê o segredo do tenant.
#   data   -> criptografia em repouso da infraestrutura: RDS, ElastiCache,
#             S3 de mídia e os próprios segredos do Secrets Manager.
#
# Separar permite dar ao task role permissão de Encrypt/Decrypt na chave de
# tenant sem lhe dar poder algum sobre os snapshots do banco.
#
# As key policies ficam no padrão (delegam à IAM da conta) de propósito: quem
# autoriza é a policy do task role, em modules/ecs. Trocar isso por uma key
# policy restritiva exigiria referenciar a role aqui e criaria um ciclo.

resource "aws_kms_key" "tenant" {
  description             = "${var.name_prefix} — envelope encryption dos segredos de tenant"
  enable_key_rotation     = var.enable_key_rotation
  deletion_window_in_days = var.kms_deletion_window_in_days
  multi_region            = false

  tags = {
    Name = "${var.name_prefix}-tenant"
  }
}

resource "aws_kms_alias" "tenant" {
  name          = "alias/${var.name_prefix}-tenant"
  target_key_id = aws_kms_key.tenant.key_id
}

resource "aws_kms_key" "data" {
  description             = "${var.name_prefix} — criptografia em repouso de RDS, Redis, S3 e Secrets Manager"
  enable_key_rotation     = var.enable_key_rotation
  deletion_window_in_days = var.kms_deletion_window_in_days
  multi_region            = false

  tags = {
    Name = "${var.name_prefix}-data"
  }
}

resource "aws_kms_alias" "data" {
  name          = "alias/${var.name_prefix}-data"
  target_key_id = aws_kms_key.data.key_id
}

# ------------------------------------------------------------------ segredos

# JWT: chave de assinatura dos access/refresh tokens. Gerada aqui e nunca
# digitada por ninguém. Rotacionar = `terraform taint` neste random_password,
# lembrando que isso invalida todas as sessões ativas.
resource "random_password" "jwt_secret" {
  length  = 64
  special = false
}

resource "aws_secretsmanager_secret" "jwt" {
  name                    = "${var.name_prefix}/jwt-secret"
  description             = "Chave de assinatura dos JWT de acesso e refresh"
  kms_key_id              = aws_kms_key.data.arn
  recovery_window_in_days = var.secret_recovery_window_in_days
}

resource "aws_secretsmanager_secret_version" "jwt" {
  secret_id     = aws_secretsmanager_secret.jwt.id
  secret_string = random_password.jwt_secret.result
}

# Chave mestra do envelope encryption: 32 bytes aleatórios em base64, o mesmo
# formato do MASTER_KEY do .env de desenvolvimento.
resource "random_bytes" "master_key" {
  length = 32
}

resource "aws_secretsmanager_secret" "master_key" {
  name                    = "${var.name_prefix}/master-key"
  description             = "Chave mestra (32 bytes base64) do envelope encryption dos segredos de tenant"
  kms_key_id              = aws_kms_key.data.arn
  recovery_window_in_days = var.secret_recovery_window_in_days
}

resource "aws_secretsmanager_secret_version" "master_key" {
  secret_id     = aws_secretsmanager_secret.master_key.id
  secret_string = random_bytes.master_key.base64
}

# Chave da OpenAI: o valor NÃO nasce do Terraform — nasce do painel da OpenAI.
# Criamos a casca com um placeholder para o ECS conseguir subir e ignoramos
# mudanças de valor, para o `apply` nunca sobrescrever a chave real.
# Depois do primeiro apply:
#   aws secretsmanager put-secret-value \
#     --secret-id <name_prefix>/openai-api-key --secret-string 'sk-...'
resource "aws_secretsmanager_secret" "openai" {
  name                    = "${var.name_prefix}/openai-api-key"
  description             = "Chave da OpenAI usada quando a conta não traz a própria (openai_source=global)"
  kms_key_id              = aws_kms_key.data.arn
  recovery_window_in_days = var.secret_recovery_window_in_days
}

resource "aws_secretsmanager_secret_version" "openai" {
  secret_id     = aws_secretsmanager_secret.openai.id
  secret_string = "PREENCHER-FORA-DO-TERRAFORM"

  lifecycle {
    ignore_changes = [secret_string]
  }
}
