terraform {
  # O bucket e a tabela são criados por deploy/terraform/bootstrap.
  #
  # O nome do bucket abaixo precisa bater com o state_bucket_name usado lá —
  # nome de bucket S3 é global, então o sufixo com o id da conta é obrigatório.
  # Em vez de editar este arquivo, prefira sobrescrever no init:
  #
  #   terraform init -backend-config="bucket=kommohub-tfstate-<conta>"
  #
  # O CI valida com `terraform init -backend=false`, que ignora este bloco por
  # completo — nenhum job de validação precisa de credencial AWS.
  backend "s3" {
    bucket = "kommohub-tfstate-123456789012"
    key    = "staging/terraform.tfstate"
    region = "sa-east-1"

    encrypt = true

    # Lock em DynamoDB. O Terraform 1.11+ também suporta `use_lockfile = true`
    # (lock nativo no próprio S3); manter a tabela por ora custa centavos e
    # funciona com qualquer versão do CLI que o time tenha instalada.
    dynamodb_table = "kommohub-tflock"
  }
}
