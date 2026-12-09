terraform {
  # Mesmo bucket de staging, chave diferente. State separado por prefixo é o
  # que garante que um apply em staging não consiga tocar em prod nem por
  # engano de diretório.
  #
  # O nome do bucket precisa bater com o state_bucket_name do bootstrap.
  # Prefira sobrescrever no init em vez de editar este arquivo:
  #
  #   terraform init -backend-config="bucket=kommohub-tfstate-<conta>"
  backend "s3" {
    bucket = "kommohub-tfstate-123456789012"
    key    = "prod/terraform.tfstate"
    region = "sa-east-1"

    encrypt = true

    dynamodb_table = "kommohub-tflock"
  }
}
