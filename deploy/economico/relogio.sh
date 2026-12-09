#!/usr/bin/env bash
# Liga o relógio da plataforma: uma regra do EventBridge que roda o `tick` a
# cada 5 minutos como task Fargate.
#
# O tick é quem dá o pulso a tudo que depende de tempo — os gatilhos
# `sem_resposta`, `periodico` e `agendado`, o tick das cadências de follow-up e
# o digest quando pedido. Nesta pilha não há Redis nem worker: este binário é o
# substituto deliberado do cron da fila.
#
# Faltava um script para isto. O `subir.sh` cria o log group do tick e o
# `publicar.sh` publica a imagem, mas ninguém criava o agendamento — então a
# imagem existia e nada a invocava. Uma conta inteira ficou sem nenhum disparo
# por tempo sem que aparecesse erro em lugar nenhum: regra por tempo que nunca
# roda não falha, apenas não acontece.
#
# Idempotente: repetir não duplica regra nem alvo.
set -euo pipefail
REGIAO=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub}
JANELA=${JANELA:-5}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/${REPO_NOME:-kommohub}"
REGRA="kommohub-tick"
PAPEL="kommohubEventos"

# Nem toda conta usa a pilha econômica. A agenciabs7, por exemplo, veio de outro
# desenho: papel de execução com outro nome, log group /kommohub/inspecao e um
# security group que não se chama kh-task. Em vez de assumir nomes, o script
# aceita cada peça por variável — e descobre sozinho quando não vierem, lendo o
# serviço da api que já roda ali. Ela é a fonte mais confiável: é a task que o
# cluster de fato consegue subir.
PAPEL_EXEC=${PAPEL_EXEC:-}
GRUPO_LOG=${GRUPO_LOG:-}
SG=${SG:-}
SUB_JSON=${SUB_JSON:-}
SERVICO_MODELO=${SERVICO_MODELO:-}
TAG_TICK=${TAG_TICK:-tick}

echo "conta $CONTA · região $REGIAO · cluster $CLUSTER · a cada ${JANELA}min"

# ---------------------------------------------------------------- papel
# O EventBridge precisa de um papel próprio para chamar RunTask e para passar o
# papel de execução à task. É o único papel novo desta pilha.
if ! aws iam get-role --role-name "$PAPEL" >/dev/null 2>&1; then
  aws iam create-role --role-name "$PAPEL" --assume-role-policy-document '{
    "Version":"2012-10-17",
    "Statement":[{"Effect":"Allow","Principal":{"Service":"events.amazonaws.com"},"Action":"sts:AssumeRole"}]
  }' >/dev/null
  echo "  papel $PAPEL criado"
fi
aws iam attach-role-policy --role-name "$PAPEL" \
  --policy-arn arn:aws:iam::aws:policy/service-role/AmazonEC2ContainerServiceEventsRole >/dev/null
PAPEL_ARN="arn:aws:iam::${CONTA}:role/${PAPEL}"

# ---------------------------------------------------------------- task
# A janela do binário acompanha o intervalo do agendador: é ela que decide quais
# disparos caem "nesta rodada". Divergir faz a regra disparar duas vezes ou
# nenhuma.
# A configuração do tick é a MESMA da api: mesmo banco, mesmas chaves, mesmo
# jeito de guardar segredo. Copiar do serviço que já roda é o que torna este
# script portátil entre contas — a dakza guarda no SSM Parameter Store, a
# agenciabs7 no Secrets Manager com outros nomes, e uma delas ainda passa a
# MASTER_KEY como variável comum. Fixar caminhos aqui fazia a task morrer antes
# de escrever a primeira linha: sem exit code, sem stream, sem pista.
if [ -n "$SERVICO_MODELO" ]; then
  echo "  copiando a configuração de $SERVICO_MODELO"
  TD_MODELO=$(aws ecs describe-services --region "$REGIAO" --cluster "$CLUSTER" --services "$SERVICO_MODELO" \
    --query 'services[0].taskDefinition' --output text)
  [ -z "$PAPEL_EXEC" ] && PAPEL_EXEC=$(aws ecs describe-task-definition --region "$REGIAO" --task-definition "$TD_MODELO" \
    --query 'taskDefinition.executionRoleArn' --output text)
  [ -z "$GRUPO_LOG" ] && GRUPO_LOG=$(aws ecs describe-task-definition --region "$REGIAO" --task-definition "$TD_MODELO" \
    --query 'taskDefinition.containerDefinitions[0].logConfiguration.options."awslogs-group"' --output text)
  SEGREDOS=$(aws ecs describe-task-definition --region "$REGIAO" --task-definition "$TD_MODELO" \
    --query 'taskDefinition.containerDefinitions[0].secrets' --output json)
  AMBIENTE=$(aws ecs describe-task-definition --region "$REGIAO" --task-definition "$TD_MODELO" \
    --query 'taskDefinition.containerDefinitions[0].environment' --output json)
  [ -z "$SG" ] && SG=$(aws ecs describe-services --region "$REGIAO" --cluster "$CLUSTER" --services "$SERVICO_MODELO" \
    --query 'services[0].networkConfiguration.awsvpcConfiguration.securityGroups[0]' --output text)
  # O campo é `subnets`, minúsculo. Com `Subnets` a consulta não falha: devolve
  # "None", que vira array JSON inválido e só aparece como erro lá na frente.
  [ -z "$SUB_JSON" ] && SUB_JSON=$(aws ecs describe-services --region "$REGIAO" --cluster "$CLUSTER" --services "$SERVICO_MODELO" \
    --query 'services[0].networkConfiguration.awsvpcConfiguration.subnets' --output text \
    | tr '\t' '\n' | sed 's/.*/"&"/' | paste -sd, -)
fi
PAPEL_EXEC=${PAPEL_EXEC:-arn:aws:iam::${CONTA}:role/kommohubExec}
GRUPO_LOG=${GRUPO_LOG:-/kommohub/tick}
SEGREDOS=${SEGREDOS:-'[{"name":"DATABASE_URL","valueFrom":"arn:aws:ssm:'"${REGIAO}:${CONTA}"':parameter/kommohub/db/url"},{"name":"JWT_SECRET","valueFrom":"arn:aws:ssm:'"${REGIAO}:${CONTA}"':parameter/kommohub/jwt"},{"name":"MASTER_KEY","valueFrom":"arn:aws:ssm:'"${REGIAO}:${CONTA}"':parameter/kommohub/master"},{"name":"SECRETS_KEY_V1","valueFrom":"arn:aws:ssm:'"${REGIAO}:${CONTA}"':parameter/kommohub/secretsv1"}]'}
AMBIENTE=${AMBIENTE:-'[{"name":"APP_ENV","value":"production"},{"name":"SCHEMA_BANCO","value":"producao"},{"name":"PUBLIC_API_URL","value":"'"${PUBLIC_API_URL:-}"'"}]'}
echo "  exec=${PAPEL_EXEC##*/} log=${GRUPO_LOG}"

cat > /tmp/kh-tick-td.json <<JSON
{"family":"kommohub-tick","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"256","memory":"512","executionRoleArn":"${PAPEL_EXEC}",
 "containerDefinitions":[{"name":"tick","image":"${REPO}:${TAG_TICK}","essential":true,
  "command":["-janela","${JANELA}m"],
  "environment":${AMBIENTE},
  "secrets":${SEGREDOS},
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"${GRUPO_LOG}",
   "awslogs-region":"${REGIAO}","awslogs-stream-prefix":"tick"}}}]}
JSON
TD=$(aws ecs register-task-definition --region "$REGIAO" --cli-input-json file:///tmp/kh-tick-td.json \
  --query 'taskDefinition.taskDefinitionArn' --output text)
rm -f /tmp/kh-tick-td.json
echo "  task definition: ${TD##*/}"

# ---------------------------------------------------------------- regra
aws events put-rule --region "$REGIAO" --name "$REGRA" \
  --schedule-expression "rate(${JANELA} minutes)" \
  --description "Relógio do KommoHub: gatilhos de tempo, cadências e digest" >/dev/null

[ -z "$SG" ] && SG=$(aws ec2 describe-security-groups --region "$REGIAO" --filters Name=group-name,Values=kh-task \
  --query 'SecurityGroups[0].GroupId' --output text)
# As subnets vão para um ARRAY JSON. Montar isso com substituição de vírgula
# dentro de aspas produz uma string só com aspas escapadas no meio — que o
# EventBridge aceita gravar e depois falha ao invocar, com o erro aparecendo
# apenas como FailedInvocations numa métrica. Aqui cada id vira um elemento.
[ -z "$SUB_JSON" ] && SUB_JSON=$(aws ec2 describe-subnets --region "$REGIAO" --filters Name=default-for-az,Values=true \
  --query 'Subnets[0:2].SubnetId' --output text | tr '\t' '\n' | sed 's/.*/"&"/' | paste -sd, -)
CLUSTER_ARN=$(aws ecs describe-clusters --region "$REGIAO" --clusters "$CLUSTER" \
  --query 'clusters[0].clusterArn' --output text)

aws events put-targets --region "$REGIAO" --rule "$REGRA" --targets "$(cat <<JSON
[{"Id":"tick","Arn":"${CLUSTER_ARN}","RoleArn":"${PAPEL_ARN}",
  "EcsParameters":{"TaskDefinitionArn":"${TD}","TaskCount":1,"LaunchType":"FARGATE",
   "NetworkConfiguration":{"awsvpcConfiguration":{"Subnets":[${SUB_JSON}],
     "SecurityGroups":["${SG}"],"AssignPublicIp":"ENABLED"}}}}]
JSON
)" >/dev/null

echo "  regra $REGRA a cada ${JANELA} minutos"
echo
echo "conferir:  aws logs tail ${GRUPO_LOG} --region $REGIAO --follow"
