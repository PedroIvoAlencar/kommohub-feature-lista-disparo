terraform {
  required_version = ">= 1.15.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }

  # Sem bloco backend de propósito: este root cria o bucket e a tabela que os
  # outros usam como backend. O state dele nasce local.
  #
  # Depois do primeiro apply há duas escolhas defensáveis:
  #   a) migrar este state para o bucket recém-criado (`terraform init
  #      -migrate-state` com um backend.tf apontando para bootstrap/terraform.tfstate);
  #   b) manter local e versionar num cofre fora do git.
  # Não versione terraform.tfstate no repositório: ele contém os ARNs das roles
  # e, dependendo do que for adicionado aqui, material sensível.
}
