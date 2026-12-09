#!/usr/bin/env bash
# Sobe a pilha ENXUTA do KommoHub numa conta AWS zerada.
#
# É a réplica do que roda em produção hoje — API + painel atrás de um ALB, com
# Postgres gerenciado — montada para custar o mínimo:
#
#   - VPC DEFAULT com subnets públicas e tasks com IP público: sem NAT Gateway
#     (~35 USD/mês por AZ economizados). O que protege as tasks é o security
#     group, que só aceita tráfego do ALB.
#   - RDS db.t4g.micro single-AZ (elegível ao free tier), 20 GB gp2.
#   - Sem Redis: a aplicação já roda sem fila (tempo real e rate limit desligam
#     sozinhos, com aviso no log). Sem CloudFront: o painel é servido pelo nginx.
#   - Segredos no SSM Parameter Store (SecureString, de graça) em vez do
#     Secrets Manager (0,40 USD por segredo por mês).
#   - Log com retenção de 14 dias.
#
# NÃO faz (depende de decisão humana):
#   - domínio, zona DNS e certificado ACM → hoje o ALB responde só em HTTP;
#   - primeiro usuário do painel (ver §"primeiro acesso" no fim);
#   - credenciais de Kommo, uazapi e OpenAI, que cada conta cadastra pelo painel.
#
# Uso:  ./subir.sh          (idempotente: repetir não duplica recurso)
set -euo pipefail

REGIAO=${REGIAO:-sa-east-1}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"

echo "conta ${CONTA} · região ${REGIAO}"

# ---------------------------------------------------------------- rede
VPC=$(aws ec2 describe-vpcs --region "$REGIAO" --filters Name=isDefault,Values=true \
  --query 'Vpcs[0].VpcId' --output text)
SUBNETS=$(aws ec2 describe-subnets --region "$REGIAO" --filters Name=default-for-az,Values=true \
  --query 'Subnets[].SubnetId' --output text | tr '\t' ',')

sg() { # nome descrição → id (cria ou devolve o existente)
  aws ec2 create-security-group --region "$REGIAO" --group-name "$1" --description "$2" \
    --vpc-id "$VPC" --query GroupId --output text 2>/dev/null ||
  aws ec2 describe-security-groups --region "$REGIAO" --filters Name=group-name,Values="$1" \
    --query 'SecurityGroups[0].GroupId' --output text
}
SG_ALB=$(sg kh-alb "ALB publico")
SG_TASK=$(sg kh-task "tasks ECS")
SG_DB=$(sg kh-db "postgres")

# O ALB aceita a internet; a task aceita só o ALB; o banco aceita só a task.
aws ec2 authorize-security-group-ingress --region "$REGIAO" --group-id "$SG_ALB" \
  --protocol tcp --port 80 --cidr 0.0.0.0/0 >/dev/null 2>&1 || true
for porta in 80 8080; do
  aws ec2 authorize-security-group-ingress --region "$REGIAO" --group-id "$SG_TASK" \
    --protocol tcp --port $porta --source-group "$SG_ALB" >/dev/null 2>&1 || true
done
aws ec2 authorize-security-group-ingress --region "$REGIAO" --group-id "$SG_DB" \
  --protocol tcp --port 5432 --source-group "$SG_TASK" >/dev/null 2>&1 || true

# ---------------------------------------------------------------- segredos
# Gerados aqui e guardados cifrados; nenhum valor é impresso nem vai para a
# task definition — o ECS resolve o parâmetro na hora de subir o contêiner.
segredo() { # nome valor → cria só se não existir
  aws ssm get-parameter --region "$REGIAO" --name "$1" >/dev/null 2>&1 ||
    aws ssm put-parameter --region "$REGIAO" --name "$1" --type SecureString --value "$2" >/dev/null
}
segredo /kommohub/db/senha  "$(openssl rand -base64 24 | tr -d '/+=' | cut -c1-24)"
segredo /kommohub/jwt       "$(openssl rand -base64 48 | tr -d '\n')"
# MASTER_KEY é AES-256: precisa decodificar para EXATAMENTE 32 bytes.
segredo /kommohub/master    "$(openssl rand -base64 32)"
# SECRETS_KEY_V1 é a chave que cifra as credenciais de cada conta: 32 bytes em hex.
segredo /kommohub/secretsv1 "$(openssl rand -hex 32)"

# ---------------------------------------------------------------- banco
if ! aws rds describe-db-instances --region "$REGIAO" --db-instance-identifier kommohub >/dev/null 2>&1; then
  SENHA=$(aws ssm get-parameter --region "$REGIAO" --name /kommohub/db/senha --with-decryption \
    --query 'Parameter.Value' --output text)
  # backup-retention-period 1: o free tier recusa valores maiores.
  aws rds create-db-instance --region "$REGIAO" \
    --db-instance-identifier kommohub --db-instance-class db.t4g.micro --engine postgres \
    --master-username kommohub --master-user-password "$SENHA" \
    --allocated-storage 20 --storage-type gp2 --no-multi-az \
    --vpc-security-group-ids "$SG_DB" --backup-retention-period 1 \
    --no-publicly-accessible --db-name kommohub >/dev/null
  echo "banco criando — leva alguns minutos"
  aws rds wait db-instance-available --region "$REGIAO" --db-instance-identifier kommohub
fi
EP=$(aws rds describe-db-instances --region "$REGIAO" --db-instance-identifier kommohub \
  --query 'DBInstances[0].Endpoint.Address' --output text)
SENHA=$(aws ssm get-parameter --region "$REGIAO" --name /kommohub/db/senha --with-decryption \
  --query 'Parameter.Value' --output text)
aws ssm put-parameter --region "$REGIAO" --name /kommohub/db/url --type SecureString --overwrite \
  --value "postgres://kommohub:${SENHA}@${EP}:5432/kommohub?sslmode=require" >/dev/null

# ---------------------------------------------------------------- ECR e logs
aws ecr create-repository --repository-name kommohub --region "$REGIAO" \
  --image-scanning-configuration scanOnPush=false >/dev/null 2>&1 || true
for g in api web tick; do
  aws logs create-log-group --region "$REGIAO" --log-group-name "/kommohub/$g" 2>/dev/null || true
  aws logs put-retention-policy --region "$REGIAO" --log-group-name "/kommohub/$g" --retention-in-days 14
done

# ---------------------------------------------------------------- IAM
TRUST='{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ecs-tasks.amazonaws.com"},"Action":"sts:AssumeRole"}]}'
aws iam create-role --role-name kommohubExec --assume-role-policy-document "$TRUST" >/dev/null 2>&1 || true
aws iam attach-role-policy --role-name kommohubExec \
  --policy-arn arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy >/dev/null 2>&1 || true
# Ler os segredos do SSM na hora de subir o contêiner.
aws iam put-role-policy --role-name kommohubExec --policy-name lerSegredos --policy-document \
  '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["ssm:GetParameters","ssm:GetParameter","kms:Decrypt"],"Resource":"*"}]}' >/dev/null
aws iam create-role --role-name kommohubTask --assume-role-policy-document "$TRUST" >/dev/null 2>&1 || true

# ---------------------------------------------------------------- mídia
# Bucket PRIVADO para a mídia dos produtos (foto, vídeo, PDF que a IA envia).
#
# Nada aqui é público. O que sai para o provedor de WhatsApp é uma URL assinada
# de vida curta, gerada no momento do envio — assim um link que vaze num log, num
# print ou no encaminhamento de um lead expira sozinho em vez de virar acesso
# permanente ao arquivo.
#
# Barato: sem versionamento e sem CloudFront. Um catálogo de produtos são alguns
# megabytes; o custo fica na casa de centavos por mês.
BUCKET="kommohub-midia-${CONTA}"
if ! aws s3api head-bucket --bucket "$BUCKET" >/dev/null 2>&1; then
  aws s3api create-bucket --bucket "$BUCKET" --region "$REGIAO" \
    --create-bucket-configuration LocationConstraint="$REGIAO" >/dev/null
  echo "bucket de mídia criado: $BUCKET"
fi
# As quatro travas de acesso público, explícitas. O padrão da AWS hoje já bloqueia,
# mas o padrão muda e um bucket de mídia de cliente não pode depender disso.
aws s3api put-public-access-block --bucket "$BUCKET" --public-access-block-configuration \
  "BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true" >/dev/null
aws s3api put-bucket-encryption --bucket "$BUCKET" --server-side-encryption-configuration \
  '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}' >/dev/null

# Ciclo de vida. Duas regras, e a primeira NÃO é "apagar tudo com 90 dias":
# isso levaria junto a foto de um produto que está em uso há um ano. A expiração
# vale só para o que a varredura marcou como ÓRFÃO — objeto sem produto
# apontando para ele.
#
# A marcação é separada da exclusão de propósito: o S3 não conhece o nosso banco
# e não tem como saber o que está em uso, e a varredura não deveria ser quem
# apaga. Cada um faz o que sabe.
#
# A segunda regra limpa upload multipart interrompido, que fica cobrando
# armazenamento invisível — não aparece na listagem de objetos.
aws s3api put-bucket-lifecycle-configuration --bucket "$BUCKET" --lifecycle-configuration '{
  "Rules": [
    {
      "ID": "orfaos-90-dias",
      "Status": "Enabled",
      "Filter": {"Tag": {"Key": "kommohub-orfao", "Value": "true"}},
      "Expiration": {"Days": 90}
    },
    {
      "ID": "multipart-interrompido",
      "Status": "Enabled",
      "Filter": {"Prefix": ""},
      "AbortIncompleteMultipartUpload": {"DaysAfterInitiation": 7}
    }
  ]
}' >/dev/null

# A varredura precisa LISTAR para achar órfão, e a aplicação não. Papel próprio
# em vez de afrouxar o da task: é a listagem que transforma uma chave vazada no
# catálogo inteiro, e ela fica fora do caminho que atende requisição.
aws iam create-role --role-name kommohubVarredura --assume-role-policy-document "$TRUST" >/dev/null 2>&1 || true
aws iam put-role-policy --role-name kommohubVarredura --policy-name midiaOrfa --policy-document "{
  \"Version\": \"2012-10-17\",
  \"Statement\": [
    {\"Effect\": \"Allow\", \"Action\": [\"s3:ListBucket\"], \"Resource\": \"arn:aws:s3:::${BUCKET}\"},
    {\"Effect\": \"Allow\", \"Action\": [\"s3:GetObjectTagging\", \"s3:PutObjectTagging\"], \"Resource\": \"arn:aws:s3:::${BUCKET}/produtos/*\"}
  ]
}" >/dev/null

# A task lê e escreve SÓ neste bucket, e só nas pastas que a aplicação usa:
# produtos/ (catálogo), audios/ (nota de voz das conversas) e anexos/
# (imagem, vídeo e documento das conversas). Instalação criada antes de uma
# pasta nova recebe a política pelo politica-midia.sh. Sem
# s3:ListBucket de propósito: a aplicação nunca lista, e não poder listar é o
# que transforma um vazamento de chave num arquivo exposto em vez de no acervo
# inteiro. O prefixo fica explícito para que uma pasta nova no código não ganhe
# permissão sozinha.
aws iam put-role-policy --role-name kommohubTask --policy-name midia --policy-document "{
  \"Version\": \"2012-10-17\",
  \"Statement\": [{
    \"Effect\": \"Allow\",
    \"Action\": [\"s3:PutObject\", \"s3:GetObject\", \"s3:DeleteObject\"],
    \"Resource\": [
      \"arn:aws:s3:::${BUCKET}/produtos/*\",
      \"arn:aws:s3:::${BUCKET}/audios/*\",
      \"arn:aws:s3:::${BUCKET}/anexos/*\"
    ]
  }]
}" >/dev/null

# ---------------------------------------------------------------- ALB
ALB=$(aws elbv2 create-load-balancer --region "$REGIAO" --name kommohub --type application \
  --scheme internet-facing --subnets ${SUBNETS//,/ } --security-groups "$SG_ALB" \
  --query 'LoadBalancers[0].LoadBalancerArn' --output text 2>/dev/null ||
  aws elbv2 describe-load-balancers --region "$REGIAO" --names kommohub \
    --query 'LoadBalancers[0].LoadBalancerArn' --output text)

tg() { # nome porta → arn
  aws elbv2 create-target-group --region "$REGIAO" --name "$1" --protocol HTTP --port "$2" \
    --vpc-id "$VPC" --target-type ip --health-check-path /healthz --matcher HttpCode=200 \
    --query 'TargetGroups[0].TargetGroupArn' --output text 2>/dev/null ||
  aws elbv2 describe-target-groups --region "$REGIAO" --names "$1" \
    --query 'TargetGroups[0].TargetGroupArn' --output text
}
# Tempo ocioso de 300 s: o envio de anexos sobe até 48 MB e espera o provedor
# baixar cada arquivo sem mandar byte ao navegador; os 60 s padrão cortariam
# com 504 um envio que deu certo.
aws elbv2 modify-load-balancer-attributes --region "$REGIAO" --load-balancer-arn "$ALB" \
  --attributes Key=idle_timeout.timeout_seconds,Value=300 >/dev/null

TG_WEB=$(tg kh-web 80)
TG_API=$(tg kh-api 8080)

LIS=$(aws elbv2 create-listener --region "$REGIAO" --load-balancer-arn "$ALB" --protocol HTTP --port 80 \
  --default-actions Type=forward,TargetGroupArn="$TG_WEB" \
  --query 'Listeners[0].ListenerArn' --output text 2>/dev/null ||
  aws elbv2 describe-listeners --region "$REGIAO" --load-balancer-arn "$ALB" \
    --query 'Listeners[0].ListenerArn' --output text)
# Mesmo roteamento da produção atual: /api/* vai para a API, o resto é o painel.
aws elbv2 create-rule --region "$REGIAO" --listener-arn "$LIS" --priority 10 \
  --conditions Field=path-pattern,Values='/api/*' \
  --actions Type=forward,TargetGroupArn="$TG_API" >/dev/null 2>&1 || true

# ---------------------------------------------------------------- ECS
aws ecs create-cluster --region "$REGIAO" --cluster-name kommohub >/dev/null 2>&1 || true

echo
echo "pronto. ALB: http://$(aws elbv2 describe-load-balancers --region "$REGIAO" --names kommohub \
  --query 'LoadBalancers[0].DNSName' --output text)"
echo
echo "Falta, nesta ordem:"
echo "  1. publicar as imagens   → ./publicar.sh"
echo "  2. aplicar o schema v1   → ./schema.sh"
echo "  3. criar os serviços     → ./servicos.sh"
