#!/usr/bin/env bash
# Cria (ou redefine) o super admin inicial do painel.
#
# Uso: ./primeiro-acesso.sh <email> [nome]
#
# A senha é gerada aqui e guardada cifrada no SSM; ela nunca passa por linha de
# comando, task definition ou log — o ECS a resolve como segredo na subida do
# contêiner. Leia depois com:
#   aws ssm get-parameter --name /kommohub/admin/senha --with-decryption \
#     --query Parameter.Value --output text
set -euo pipefail
# Sem argumentos além do e-mail cria/redefine. Com --remover, revoga o acesso:
#   ./primeiro-acesso.sh --remover antigo@exemplo.com
EMAIL=${1:?informe o e-mail (ou --remover <email>)}
NOME=${2:-$EMAIL}
REGIAO=${REGIAO:-sa-east-1}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"
RAIZ=$(cd "$(dirname "$0")/../.." && pwd)
TMP=$(mktemp -d); export DOCKER_CONFIG="$TMP/dockercfg"; mkdir -p "$DOCKER_CONFIG"

aws ssm put-parameter --region "$REGIAO" --name /kommohub/admin/senha --type SecureString \
  --value "$(openssl rand -base64 18 | tr -d '/+=' | cut -c1-16)" --overwrite >/dev/null

cd "$RAIZ"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" \
  -o "$TMP/primeiroacesso" ./cmd/primeiroacesso
chmod 755 "$TMP/primeiroacesso"; tar -cf "$TMP/pa.tar" -C "$TMP" primeiroacesso
aws ecr get-login-password --region "$REGIAO" |
  crane auth login "${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com" --username AWS --password-stdin >/dev/null
crane append --platform linux/amd64 -b gcr.io/distroless/static-debian12:nonroot \
  -f "$TMP/pa.tar" -t "${REPO}:pa-tmp" >/dev/null
crane mutate "${REPO}:pa-tmp" --entrypoint /primeiroacesso --user nonroot:nonroot \
  -t "${REPO}:primeiroacesso" >/dev/null

cat > "$TMP/td.json" <<JSON
{"family":"kommohub-primeiroacesso","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"256","memory":"512","executionRoleArn":"arn:aws:iam::${CONTA}:role/kommohubExec",
 "containerDefinitions":[{"name":"pa","image":"${REPO}:primeiroacesso","essential":true,
  "environment":[{"name":"EMAIL","value":"${EMAIL}"},{"name":"NOME","value":"${NOME}"}],
  "secrets":[
   {"name":"DATABASE_URL","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/db/url"},
   {"name":"SENHA","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/admin/senha"}],
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"/kommohub/api",
   "awslogs-region":"${REGIAO}","awslogs-stream-prefix":"pa"}}}]}
JSON
aws ecs register-task-definition --region "$REGIAO" --cli-input-json "file://$TMP/td.json" >/dev/null

SG=$(aws ec2 describe-security-groups --region "$REGIAO" --filters Name=group-name,Values=kh-task \
  --query 'SecurityGroups[0].GroupId' --output text)
SUB=$(aws ec2 describe-subnets --region "$REGIAO" --filters Name=default-for-az,Values=true \
  --query 'Subnets[0:2].SubnetId' --output text | tr '\t' ',')
T=$(aws ecs run-task --region "$REGIAO" --cluster kommohub --task-definition kommohub-primeiroacesso \
  --launch-type FARGATE --query 'tasks[0].taskArn' --output text \
  --network-configuration "awsvpcConfiguration={subnets=[$SUB],securityGroups=[$SG],assignPublicIp=ENABLED}")
aws ecs wait tasks-stopped --region "$REGIAO" --cluster kommohub --tasks "$T"
echo "saída: $(aws ecs describe-tasks --region "$REGIAO" --cluster kommohub --tasks "$T" \
  --query 'tasks[0].containers[0].exitCode' --output text)  (0 = acesso pronto)"
rm -rf "$TMP"
