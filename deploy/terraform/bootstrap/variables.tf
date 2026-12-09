variable "aws_region" {
  description = "Região onde ficam o bucket de state e a tabela de lock."
  type        = string
  default     = "sa-east-1"
}

variable "project" {
  description = "Nome do projeto, usado nas tags padrão."
  type        = string
  default     = "kommohub"
}

variable "state_bucket_name" {
  description = "Nome do bucket de state. Nome de bucket S3 é global — inclua o id da conta ou outro sufixo único."
  type        = string
}

variable "lock_table_name" {
  description = "Nome da tabela DynamoDB de lock."
  type        = string
  default     = "kommohub-tflock"
}

variable "state_noncurrent_version_expiration_days" {
  description = "Dias até uma versão antiga do state ser expirada. Versionamento é a rede de segurança contra um apply destrutivo."
  type        = number
  default     = 365
}

# ------------------------------------------------------------------ ECR

variable "ecr_repository_name" {
  description = "Repositório ECR compartilhado por staging e prod. Uma imagem, dois comandos (§7 do plano)."
  type        = string
  default     = "kommohub"
}

variable "ecr_keep_last_images" {
  description = "Quantas imagens o lifecycle policy mantém antes de expirar as mais antigas."
  type        = number
  default     = 20
}

# ------------------------------------------------------------------ OIDC

variable "create_github_oidc" {
  description = "Cria o provedor OIDC do GitHub e as roles de deploy. Deixe false se a conta já tem o provedor (só pode existir um por conta)."
  type        = bool
  default     = true
}

variable "github_repository" {
  description = "Repositório no formato dono/nome. É o que amarra a role a este repo e a nenhum outro."
  type        = string
  default     = "agenciabs7/kommohub"

  validation {
    condition     = can(regex("^[^/]+/[^/]+$", var.github_repository))
    error_message = "github_repository precisa estar no formato dono/nome."
  }
}

variable "staging_deploy_branch" {
  description = "Branch autorizado a assumir a role de staging."
  type        = string
  default     = "main"
}

variable "prod_environment_name" {
  description = <<-EOT
    Nome do Environment do GitHub que autoriza a role de prod.

    Esta é a peça central do controle: a condição de trust exige
    `repo:<repo>:environment:<nome>`, e só um job que declara
    `environment: production` recebe um token com esse subject. Combinado com
    os required reviewers do Environment, nenhum push consegue chegar em prod
    sem aprovação humana — nem um workflow malicioso num fork.
  EOT
  type        = string
  default     = "production"
}

variable "deploy_policy_arns" {
  description = <<-EOT
    Policies anexadas às roles de deploy.

    AdministratorAccess por padrão porque este Terraform cria IAM, KMS, VPC,
    RDS e CloudFront — uma policy realmente mínima aqui é um projeto próprio, e
    uma policy quase-mínima que quebra o apply na madrugada é pior do que uma
    ampla e auditada. O que segura o risco é o trust: só este repositório, só
    este branch, só este environment, com token de vida curta.

    Restrinja quando a topologia estabilizar — o candidato natural é gerar a
    policy a partir do `terraform plan` e trocar por permission boundaries.
  EOT
  type        = list(string)
  default     = ["arn:aws:iam::aws:policy/AdministratorAccess"]
}

variable "create_plan_role" {
  description = "Cria uma role somente-leitura para o `terraform plan` em pull request, inclusive de fork."
  type        = bool
  default     = true
}
