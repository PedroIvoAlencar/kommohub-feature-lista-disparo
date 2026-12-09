#!/usr/bin/env bash
# Roda uma consulta no banco desta conta, de dentro da VPC.
#
# O RDS é privado: não há como abrir um psql da sua máquina. Isto sobe uma task
# Fargate com a imagem do postgres, roda a consulta e devolve o resultado pelo
# CloudWatch. Cada chamada leva ~90s por causa da subida da task — vale juntar
# tudo que você quer saber numa consulta só.
#
# Uso:
#   echo "SELECT ..." | SQL_TEXTO="SELECT ..." ./consulta.sh
#
# Escreva consultas de LEITURA. Nada aqui impede um UPDATE, e é justamente por
# isso que este aviso existe: para escrita há o varredura, que tem ensaio.
set -euo pipefail
REGIAO=${REGIAO:-sa-east-1}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"
SQL=$(cat)
TMP=$(mktemp -d)
python3 - "$TMP/td.json" "$REGIAO" "$CONTA" "$REPO" <<'PY'
import json,sys,os
destino, regiao, conta, repo = sys.argv[1:5]
sql = os.environ["SQL_TEXTO"]
td = {
 "family":"kommohub-consulta","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"256","memory":"512","executionRoleArn":f"arn:aws:iam::{conta}:role/kommohubExec",
 "containerDefinitions":[{"name":"consulta","image":"postgres:16-alpine","essential":True,
  "entryPoint":["sh","-c"],
  "command":[f'psql "$DATABASE_URL" -X -A -F" | " -v ON_ERROR_STOP=1 -c {json.dumps(sql)}'],
  "secrets":[{"name":"DATABASE_URL","valueFrom":f"arn:aws:ssm:{regiao}:{conta}:parameter/kommohub/db/url"}],
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"/kommohub/api",
   "awslogs-region":regiao,"awslogs-stream-prefix":"consulta"}}}]}
open(destino,"w").write(json.dumps(td))
PY
aws ecs register-task-definition --region "$REGIAO" --cli-input-json "file://$TMP/td.json" >/dev/null
SG=$(aws ecs describe-services --region "$REGIAO" --cluster kommohub --services kommohub-api \
  --query 'services[0].networkConfiguration.awsvpcConfiguration.securityGroups[0]' --output text)
SUB=$(aws ecs describe-services --region "$REGIAO" --cluster kommohub --services kommohub-api \
  --query 'services[0].networkConfiguration.awsvpcConfiguration.subnets' --output text | tr '\t' ',')
T=$(aws ecs run-task --region "$REGIAO" --cluster kommohub --task-definition kommohub-consulta \
  --launch-type FARGATE --query 'tasks[0].taskArn' --output text \
  --network-configuration "awsvpcConfiguration={subnets=[$SUB],securityGroups=[$SG],assignPublicIp=ENABLED}")
aws ecs wait tasks-stopped --region "$REGIAO" --cluster kommohub --tasks "$T"
ID=${T##*/}
# Lê o stream da própria task. O `logs tail --format short` que estava aqui não
# traz o nome do stream, e filtrar a saída dele pelo id da task não devolvia
# nada — a consulta rodava e o resultado sumia em silêncio.
SAIDA=$(aws ecs describe-tasks --region "$REGIAO" --cluster kommohub --tasks "$T" \
  --query 'tasks[0].containers[0].exitCode' --output text)
aws logs get-log-events --region "$REGIAO" --log-group-name /kommohub/api \
  --log-stream-name "consulta/consulta/$ID" --start-from-head --query 'events[].message' --output json \
  | python3 -c 'import json,sys; print("\n".join(json.load(sys.stdin)))'
[ "$SAIDA" = "0" ] || echo "a consulta saiu com $SAIDA — o erro do psql está acima"
rm -rf "$TMP"
