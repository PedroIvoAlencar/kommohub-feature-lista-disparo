#!/usr/bin/env bash
# Registra as task definitions e cria/atualiza os serviços api e web.
set -euo pipefail
REGIAO=${REGIAO:-sa-east-1}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"
TMP=$(mktemp -d)

# PUBLIC_API_URL é o endereço pelo qual o MUNDO alcança esta API. Dela saem as
# URLs de webhook que o painel manda o operador colar no uazapi e no Kommo, e a
# URL exclusiva de cada automação.
#
# Sem a variável, a config cai em http://localhost:8080 — e aí o painel exibe,
# com toda a confiança, um endereço que só existe dentro do contêiner. O
# operador cola isso no provedor e nenhuma mensagem chega, sem erro em lugar
# nenhum. Foi o que aconteceu na primeira instalação da zielhub.
#
# Quando o domínio ainda não existe (este script costuma rodar antes do
# https.sh), o padrão é o DNS do próprio ALB: feio, mas alcançável de verdade.
# Depois de apontar o domínio, rode de novo com PUBLIC_API_URL definida.
if [ -z "${PUBLIC_API_URL:-}" ]; then
  ALB_DNS=$(aws elbv2 describe-load-balancers --region "$REGIAO" --names kommohub \
    --query 'LoadBalancers[0].DNSName' --output text 2>/dev/null || echo "")
  [ -n "$ALB_DNS" ] && [ "$ALB_DNS" != "None" ] && PUBLIC_API_URL="http://${ALB_DNS}/api"
fi
: "${PUBLIC_API_URL:?defina PUBLIC_API_URL (ex.: https://kommohub.seucliente.com/api)}"
PUBLIC_ORIGIN="${PUBLIC_API_URL%/api}"
echo "URL pública da API: $PUBLIC_API_URL"

# SCHEMA_BANCO=producao: a aplicação fala com as 29 tabelas que já existem (o
# schema do v1). Com o valor errado ela procura o schema da v2 e o login quebra
# com "column org_id does not exist".
cat > "$TMP/api.json" <<JSON
{"family":"kommohub-api","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"256","memory":"512","executionRoleArn":"arn:aws:iam::${CONTA}:role/kommohubExec",
 "taskRoleArn":"arn:aws:iam::${CONTA}:role/kommohubTask",
 "containerDefinitions":[{"name":"api","image":"${REPO}:api","essential":true,
  "portMappings":[{"containerPort":8080,"protocol":"tcp"}],
  "environment":[{"name":"APP_ENV","value":"production"},{"name":"LOG_LEVEL","value":"info"},
   {"name":"HTTP_ADDR","value":":8080"},{"name":"SCHEMA_BANCO","value":"producao"},
   {"name":"PUBLIC_API_URL","value":"${PUBLIC_API_URL}"},
   {"name":"CORS_ORIGINS","value":"${PUBLIC_ORIGIN}"},
   {"name":"MIDIA_BUCKET","value":"${MIDIA_BUCKET:-kommohub-midia-${CONTA}}"}],
  "secrets":[
   {"name":"DATABASE_URL","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/db/url"},
   {"name":"JWT_SECRET","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/jwt"},
   {"name":"MASTER_KEY","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/master"},
   {"name":"SECRETS_KEY_V1","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/secretsv1"}],
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"/kommohub/api",
   "awslogs-region":"${REGIAO}","awslogs-stream-prefix":"api"}}}]}
JSON
cat > "$TMP/web.json" <<JSON
{"family":"kommohub-web","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"256","memory":"512","executionRoleArn":"arn:aws:iam::${CONTA}:role/kommohubExec",
 "containerDefinitions":[{"name":"web","image":"${REPO}:web","essential":true,
  "portMappings":[{"containerPort":80,"protocol":"tcp"}],
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"/kommohub/web",
   "awslogs-region":"${REGIAO}","awslogs-stream-prefix":"web"}}}]}
JSON
for f in api web; do
  aws ecs register-task-definition --region "$REGIAO" --cli-input-json "file://$TMP/$f.json" >/dev/null
done

SG=$(aws ec2 describe-security-groups --region "$REGIAO" --filters Name=group-name,Values=kh-task \
  --query 'SecurityGroups[0].GroupId' --output text)
SUB=$(aws ec2 describe-subnets --region "$REGIAO" --filters Name=default-for-az,Values=true \
  --query 'Subnets[0:2].SubnetId' --output text | tr '\t' ',')
NET="awsvpcConfiguration={subnets=[$SUB],securityGroups=[$SG],assignPublicIp=ENABLED}"

for s in api web; do
  porta=8080; [ "$s" = web ] && porta=80
  TG=$(aws elbv2 describe-target-groups --region "$REGIAO" --names "kh-$s" \
    --query 'TargetGroups[0].TargetGroupArn' --output text)
  if aws ecs describe-services --region "$REGIAO" --cluster kommohub --services "kommohub-$s" \
      --query 'services[0].status' --output text 2>/dev/null | grep -q ACTIVE; then
    aws ecs update-service --region "$REGIAO" --cluster kommohub --service "kommohub-$s" \
      --task-definition "kommohub-$s" --force-new-deployment >/dev/null
    echo "  kommohub-$s atualizado"
  else
    aws ecs create-service --region "$REGIAO" --cluster kommohub --service-name "kommohub-$s" \
      --task-definition "kommohub-$s" --desired-count 1 --launch-type FARGATE \
      --network-configuration "$NET" --health-check-grace-period-seconds 60 \
      --load-balancers "targetGroupArn=$TG,containerName=$s,containerPort=$porta" >/dev/null
    echo "  kommohub-$s criado"
  fi
done
rm -rf "$TMP"
