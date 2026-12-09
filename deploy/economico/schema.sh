#!/usr/bin/env bash
# Aplica docs/schema-producao-v1.sql no banco novo.
#
# O banco não é público, então a carga roda DE DENTRO da VPC: uma task Fargate
# com a imagem do postgres (que traz o psql) e o schema embutido.
set -euo pipefail
REGIAO=${REGIAO:-sa-east-1}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"
RAIZ=$(cd "$(dirname "$0")/../.." && pwd)
TMP=$(mktemp -d); export DOCKER_CONFIG="$TMP/dockercfg"; mkdir -p "$DOCKER_CONFIG"

aws ecr get-login-password --region "$REGIAO" |
  crane auth login "${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com" --username AWS --password-stdin
cp "$RAIZ/docs/schema-producao-v1.sql" "$TMP/schema.sql"
tar -cf "$TMP/carga.tar" -C "$TMP" schema.sql
crane append --platform linux/amd64 -b postgres:16-alpine -f "$TMP/carga.tar" -t "${REPO}:carga" >/dev/null

cat > "$TMP/td.json" <<JSON
{"family":"kommohub-carga","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"256","memory":"512","executionRoleArn":"arn:aws:iam::${CONTA}:role/kommohubExec",
 "containerDefinitions":[{"name":"carga","image":"${REPO}:carga","essential":true,
  "entryPoint":["sh","-c"],
  "command":["psql \"\$DATABASE_URL\" -v ON_ERROR_STOP=1 -f /schema.sql && echo SCHEMA_APLICADO"],
  "secrets":[{"name":"DATABASE_URL","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/db/url"}],
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"/kommohub/api",
   "awslogs-region":"${REGIAO}","awslogs-stream-prefix":"carga"}}}]}
JSON
aws ecs register-task-definition --region "$REGIAO" --cli-input-json "file://$TMP/td.json" >/dev/null

SG=$(aws ec2 describe-security-groups --region "$REGIAO" --filters Name=group-name,Values=kh-task \
  --query 'SecurityGroups[0].GroupId' --output text)
SUB=$(aws ec2 describe-subnets --region "$REGIAO" --filters Name=default-for-az,Values=true \
  --query 'Subnets[0:2].SubnetId' --output text | tr '\t' ',')
T=$(aws ecs run-task --region "$REGIAO" --cluster kommohub --task-definition kommohub-carga \
  --launch-type FARGATE --query 'tasks[0].taskArn' --output text \
  --network-configuration "awsvpcConfiguration={subnets=[$SUB],securityGroups=[$SG],assignPublicIp=ENABLED}")
aws ecs wait tasks-stopped --region "$REGIAO" --cluster kommohub --tasks "$T"
echo "saída: $(aws ecs describe-tasks --region "$REGIAO" --cluster kommohub --tasks "$T" \
  --query 'tasks[0].containers[0].exitCode' --output text)  (0 = schema aplicado)"
rm -rf "$TMP"
