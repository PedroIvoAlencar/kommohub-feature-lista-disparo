#!/usr/bin/env bash
# Implanta a versão deste diretório NESTA instalação (a conta do perfil), na
# ordem que não pode ser esquecida:
#
#   1. publica as imagens (publicar.sh)
#   2. aplica as migrations (migrar.sh aplicar) — se falhar, PARA aqui, com a
#      API antiga no ar
#   3. troca as tasks da API e do painel e espera estabilizar
#   4. confere que o digest que ficou rodando é o que foi publicado, e o /healthz
#
# Antes do migrador, o passo 2 era uma DDL à mão que alguém precisava lembrar
# de rodar antes do 3 — e a tela de uma chave nova dava 500 quando esquecia.
#
# Para a frota inteira (várias contas), use frota.sh, que faz o mesmo por conta.
set -euo pipefail
AQUI=$(cd "$(dirname "$0")" && pwd)
PERFIL=${PERFIL:-default}
REGIAO=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub}
SERVICO_API=${SERVICO_API:-kommohub-api}
SERVICO_WEB=${SERVICO_WEB:-kommohub-web}
aws_() { aws --profile "$PERFIL" --region "$REGIAO" "$@"; }

CONTA=$(aws_ sts get-caller-identity --query Account --output text)
echo "== implantar na conta $CONTA · cluster $CLUSTER =="

echo "-- 1/4 publicando as imagens"
AWS_PROFILE="$PERFIL" REGIAO="$REGIAO" "$AQUI/publicar.sh"

echo "-- 2/4 migrations"
PERFIL="$PERFIL" REGIAO="$REGIAO" CLUSTER="$CLUSTER" SERVICO_API="$SERVICO_API" \
  MIGRADOR_ORIGEM="implantar.sh $(whoami)@$(hostname -s) $(date -u +%Y-%m-%dT%H:%MZ)" \
  "$AQUI/migrar.sh" aplicar \
  || { echo "== as migrations FALHARAM: as tasks NÃO foram trocadas, a API antiga segue no ar =="; exit 1; }

echo "-- 3/4 trocando as tasks"
for s in "$SERVICO_API" "$SERVICO_WEB"; do
  aws_ ecs update-service --cluster "$CLUSTER" --service "$s" --force-new-deployment \
    --query 'service.serviceName' --output text
done
aws_ ecs wait services-stable --cluster "$CLUSTER" --services "$SERVICO_API" "$SERVICO_WEB" \
  || { echo "== as tasks NÃO estabilizaram no tempo esperado — confira os eventos do serviço =="; exit 1; }

echo "-- 4/4 conferindo"
# O digest publicado é lido do ECR, não do que o push imprimiu: um login que
# falha em silêncio faz o push "passar" sem ter subido nada (já aconteceu).
IMAGEM=$(aws_ ecs describe-task-definition --task-definition \
  "$(aws_ ecs describe-services --cluster "$CLUSTER" --services "$SERVICO_API" --query 'services[0].taskDefinition' --output text)" \
  --query 'taskDefinition.containerDefinitions[0].image' --output text)
REPO=${IMAGEM##*/}; TAG=${REPO##*:}; REPO=${REPO%%:*}
ESPERADO=$(aws_ ecr describe-images --repository-name "$REPO" --image-ids imageTag="$TAG" \
  --query 'imageDetails[0].imageDigest' --output text)
TAREFAS=$(aws_ ecs list-tasks --cluster "$CLUSTER" --service-name "$SERVICO_API" --desired-status RUNNING --query 'taskArns[]' --output text)
RODANDO=$(aws_ ecs describe-tasks --cluster "$CLUSTER" --tasks $TAREFAS --query 'tasks[0].containers[0].imageDigest' --output text)
if [ "$RODANDO" != "$ESPERADO" ]; then
  echo "== DIGEST DIVERGE: rodando $RODANDO, publicado $ESPERADO =="; exit 1
fi
echo "   digest confere: ${RODANDO:0:19}"

URL=$(aws_ ecs describe-task-definition --task-definition \
  "$(aws_ ecs describe-services --cluster "$CLUSTER" --services "$SERVICO_API" --query 'services[0].taskDefinition' --output text)" \
  --query "taskDefinition.containerDefinitions[0].environment[?name=='PUBLIC_API_URL'].value | [0]" --output text)
if [ -n "$URL" ] && [ "$URL" != "None" ]; then
  COD=$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 "${URL%/}/healthz" || true)
  echo "   ${URL%/}/healthz → $COD"
  [ "$COD" = "200" ] || exit 1
fi
echo "== implantado =="
