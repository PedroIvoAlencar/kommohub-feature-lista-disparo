# Copie para bootstrap.auto.tfvars (ou passe com -var-file) e ajuste.
# Nada aqui é segredo: são nomes e identificadores públicos.

aws_region = "sa-east-1"
project    = "kommohub"

# Nome de bucket S3 é global. Troque 123456789012 pelo id da SUA conta —
# sem isso o apply falha com BucketAlreadyExists de forma confusa.
state_bucket_name = "kommohub-tfstate-123456789012"
lock_table_name   = "kommohub-tflock"

# Um ano de versões antigas do state. Barato e já salvou muito apply infeliz.
state_noncurrent_version_expiration_days = 365

# ---------------------------------------------------------------- ECR
# Compartilhado entre staging e prod: é o que permite promover para produção
# exatamente a imagem que passou em staging, verificável por digest.
ecr_repository_name  = "kommohub"
ecr_keep_last_images = 20

# ---------------------------------------------------------------- OIDC
# Só pode existir UM provedor OIDC do GitHub por conta AWS. Se a conta já tem
# (outro projeto criou), deixe false e crie as roles manualmente apontando para
# o provedor existente.
create_github_oidc = true

github_repository     = "agenciabs7/kommohub"
staging_deploy_branch = "main"
prod_environment_name = "production"

create_plan_role = true

# Leia o comentário da variável antes de mexer: o que segura o risco aqui é a
# condição de trust, não a policy.
deploy_policy_arns = ["arn:aws:iam::aws:policy/AdministratorAccess"]
