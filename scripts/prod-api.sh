#!/usr/bin/env bash
# Sobe a API v2 como task descartável DENTRO da VPC de produção.
#
# O RDS não é público e o security group só aceita as tasks do cluster, então
# rodar de dentro é o único caminho até o banco sem expor a instância.
#
# O que este script cria e o que NÃO toca:
#   cria  — uma task definition própria, um SG temporário liberando a porta
#           8080 só para o seu IP, e uma task Fargate avulsa;
#   NÃO toca — nos cinco serviços do v1, no SG deles, nem no banco.
set -euo pipefail
cd "$(dirname "$0")/.."

R=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub-prod}
ACC=$(aws sts get-caller-identity --query Account --output text)
SUBNETS=${SUBNETS:-subnet-045dd177f8991826b,subnet-03213fc85b8da4b85}
SG_TASKS=${SG_TASKS:-sg-0cfa744a0ff37c7d7}
VPC=${VPC:-vpc-09ddd4e2b6536f93c}
export AWS_PAGER=""

arquivo_task=.prod-api-task
arquivo_ip=.prod-api-ip

sg_temporario() {
  local sg
  sg=$(aws ec2 describe-security-groups --region "$R" \
        --filters Name=group-name,Values=kommohub-v2-verificacao-temp \
        --query 'SecurityGroups[0].GroupId' --output text 2>/dev/null || true)
  if [ -z "$sg" ] || [ "$sg" = "None" ]; then
    sg=$(aws ec2 create-security-group --region "$R" \
          --group-name kommohub-v2-verificacao-temp \
          --description "Temporario: acesso do dev a task de verificacao da v2" \
          --vpc-id "$VPC" --query GroupId --output text)
  fi
  local ip; ip=$(curl -s --max-time 10 https://checkip.amazonaws.com | tr -d '\n')
  aws ec2 authorize-security-group-ingress --region "$R" --group-id "$sg" \
      --protocol tcp --port 8080 --cidr "${ip}/32" >/dev/null 2>&1 || true
  echo "$sg"
}

case "${1:-subir}" in
  subir)
    ctx=$(mktemp -d); cp bin/api-amd64 "$ctx/api"
    printf 'FROM gcr.io/distroless/static-debian12:nonroot\nCOPY api /api\nUSER nonroot:nonroot\nENTRYPOINT ["/api"]\n' > "$ctx/Dockerfile"
    aws ecr get-login-password --region "$R" | docker login --username AWS --password-stdin "${ACC}.dkr.ecr.${R}.amazonaws.com" >/dev/null
    docker build --platform linux/amd64 -q -t "${ACC}.dkr.ecr.${R}.amazonaws.com/kommohub-prod:v2-verificacao" "$ctx" >/dev/null
    docker push -q "${ACC}.dkr.ecr.${R}.amazonaws.com/kommohub-prod:v2-verificacao" >/dev/null
    rm -rf "$ctx"

    [ -f "$arquivo_task" ] && aws ecs stop-task --region "$R" --cluster "$CLUSTER" --task "$(cat $arquivo_task)" >/dev/null 2>&1 || true
    sg=$(sg_temporario)

    task=$(aws ecs run-task --region "$R" --cluster "$CLUSTER" --launch-type FARGATE \
      --task-definition kommohub-v2-verificacao \
      --network-configuration "awsvpcConfiguration={subnets=[${SUBNETS}],securityGroups=[${SG_TASKS},${sg}],assignPublicIp=ENABLED}" \
      --query 'tasks[0].taskArn' --output text)
    echo "$task" > "$arquivo_task"

    until [ "$(aws ecs describe-tasks --region "$R" --cluster "$CLUSTER" --tasks "$task" --query 'tasks[0].lastStatus' --output text)" = "RUNNING" ]; do sleep 5; done
    eni=$(aws ecs describe-tasks --region "$R" --cluster "$CLUSTER" --tasks "$task" \
          --query "tasks[0].attachments[0].details[?name=='networkInterfaceId'].value" --output text)
    ip=$(aws ec2 describe-network-interfaces --region "$R" --network-interface-ids "$eni" \
          --query 'NetworkInterfaces[0].Association.PublicIp' --output text)
    echo "$ip" > "$arquivo_ip"

    printf 'services:\n  web:\n    environment:\n      VITE_API_PROXY_TARGET: http://%s:8080\n' "$ip" > docker-compose.producao.yml
    docker compose -f docker-compose.yml -f docker-compose.producao.yml up -d web >/dev/null 2>&1
    echo "API de produção: http://${ip}:8080   painel: http://localhost:5173"
    echo "parar com: make prod-api-parar"
    ;;

  parar)
    [ -f "$arquivo_task" ] || { echo "nenhuma task registrada"; exit 0; }
    aws ecs stop-task --region "$R" --cluster "$CLUSTER" --task "$(cat $arquivo_task)" >/dev/null
    rm -f "$arquivo_task" "$arquivo_ip" docker-compose.producao.yml
    echo "task parada; o painel volta ao banco local no próximo \`make up\`"
    ;;

  schema)
    echo "extraia com a task kommohub-inspecao-schema e salve em schema/producao/"
    ;;
esac
