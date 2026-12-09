#!/usr/bin/env bash
# Roda o cmd/varredura como task Fargate DENTRO da VPC de produção — o único
# caminho até o RDS (não é público; o SG só aceita as tasks do cluster).
#
# Deriva a task definition da verificação (mesmo env/segredos/roles/log), só
# troca a imagem e o entrypoint para o binário da varredura. Os argumentos deste
# script são os flags do varredura:
#
#   scripts/varredura-prod.sh                         # DRY-RUN, todas as contas
#   scripts/varredura-prod.sh -max 50                 # DRY-RUN, 50 por conta
#   scripts/varredura-prod.sh -conta <id> -max 50     # DRY-RUN, uma conta
#   scripts/varredura-prod.sh -conta <id> -gravar -max 50   # GRAVA (irreversível!)
#
# NUNCA passe --gravar sem antes ter conferido o dry-run.
set -euo pipefail
cd "$(dirname "$0")/.."

R=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub-prod}
ACC=$(aws sts get-caller-identity --query Account --output text)
SUBNETS=${SUBNETS:-subnet-045dd177f8991826b,subnet-03213fc85b8da4b85}
SG_TASKS=${SG_TASKS:-sg-0cfa744a0ff37c7d7}
REPO="${ACC}.dkr.ecr.${R}.amazonaws.com/kommohub-prod"
export AWS_PAGER=""

echo "== build + push da imagem do varredura =="
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/varredura-amd64 ./cmd/varredura
ctx=$(mktemp -d)
cp bin/varredura-amd64 "$ctx/varredura"
printf 'FROM gcr.io/distroless/static-debian12:nonroot\nCOPY varredura /varredura\nUSER nonroot:nonroot\nENTRYPOINT ["/varredura"]\n' >"$ctx/Dockerfile"
aws ecr get-login-password --region "$R" | docker login --username AWS --password-stdin "$REPO" >/dev/null
docker build --platform linux/amd64 -q -t "${REPO}:varredura" "$ctx" >/dev/null
docker push -q "${REPO}:varredura" >/dev/null
rm -rf "$ctx"

echo "== registra a task definition kommohub-varredura (deriva da verificação) =="
td=$(aws ecs describe-task-definition --region "$R" --task-definition kommohub-v2-verificacao --query taskDefinition --output json)
echo "$td" | jq --arg img "${REPO}:varredura" '
    .containerDefinitions[0].image = $img
  | .containerDefinitions[0].name = "varredura"
  | del(.containerDefinitions[0].portMappings)
  | .family = "kommohub-varredura"
  | {family, executionRoleArn, taskRoleArn, networkMode, containerDefinitions, requiresCompatibilities, cpu, memory}
  | with_entries(select(.value != null))' >/tmp/varredura-td.json
aws ecs register-task-definition --region "$R" --cli-input-json file:///tmp/varredura-td.json --query 'taskDefinition.taskDefinitionArn' --output text >/dev/null

echo "== roda a task — flags: ${*:-(nenhum: dry-run, todas as contas)} =="
overrides=""
if [ "$#" -gt 0 ]; then
  cmd=$(printf '%s\n' "$@" | jq -R . | jq -sc .)
  overrides="--overrides {\"containerOverrides\":[{\"name\":\"varredura\",\"command\":${cmd}}]}"
fi
# shellcheck disable=SC2086
task=$(aws ecs run-task --region "$R" --cluster "$CLUSTER" --launch-type FARGATE \
  --task-definition kommohub-varredura $overrides \
  --network-configuration "awsvpcConfiguration={subnets=[${SUBNETS}],securityGroups=[${SG_TASKS}],assignPublicIp=ENABLED}" \
  --query 'tasks[0].taskArn' --output text)
echo "task: $task"

# A task roda de forma INDEPENDENTE no ECS — não seguramos o processo esperando
# (um waiter que estoura, ou o shell que morre, não afeta a task nem o log). O
# relatório vai para o CloudWatch e é buscado depois, sobrevivendo a reinícios.
id=$(basename "$task")
echo "== task lançada: $id — roda sozinha no ECS =="
echo "relatório (quando terminar):"
echo "  aws logs get-log-events --region $R --log-group-name /kommohub/inspecao --log-stream-name v2/varredura/$id --start-from-head --query 'events[].message' --output text"
echo "status:"
echo "  aws ecs describe-tasks --region $R --cluster $CLUSTER --tasks $id --query 'tasks[0].lastStatus' --output text"
