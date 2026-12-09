#!/usr/bin/env bash
# Roda a banca de modelos (ou o smoke dos provedores) como task Fargate dentro
# da VPC, baixa a saída do CloudWatch e gera o relatório.
#
# A banca LÊ conversas reais — com um pool que o Postgres impede de escrever —
# e manda cada momento, mascarado, aos modelos candidatos. Gasta dinheiro das
# chaves da PLATAFORMA, nunca da chave de um cliente: por isso exige os
# parâmetros /kommohub/openai e /kommohub/deepseek no SSM.
#
# Uso:
#   ./banca.sh -smoke-provedores
#   ./banca.sh -banca -banca-contas <id>,<id> [-banca-momentos 20] [-banca-orcamento-usd 20] ...
#
# Antes: ./publicar.sh (a imagem :varredura precisa ter a banca).
set -euo pipefail
REGIAO=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"
RAIZ=$(cd "$(dirname "$0")/../.." && pwd)
[ $# -gt 0 ] || { sed -n '2,15p' "$0"; exit 1; }

# As chaves da plataforma: sem elas a banca não roda, e este script NÃO as
# cria — chave é decisão (e custo) de quem administra a conta.
for p in openai deepseek; do
  if ! aws ssm get-parameter --region "$REGIAO" --name "/kommohub/$p" --query Parameter.Name --output text >/dev/null 2>&1; then
    echo "falta o parâmetro /kommohub/$p no SSM. Crie com a chave da agência:"
    echo "  aws ssm put-parameter --region $REGIAO --name /kommohub/$p --type SecureString --value '<chave>'"
    exit 1
  fi
done

CMD=$(python3 -c 'import json,sys; print(json.dumps(sys.argv[1:]))' "$@")
echo "conta $CONTA · região $REGIAO · varredura $*"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cat > "$TMP/td.json" <<JSON
{"family":"kommohub-banca","networkMode":"awsvpc","requiresCompatibilities":["FARGATE"],
 "cpu":"512","memory":"1024","executionRoleArn":"arn:aws:iam::${CONTA}:role/kommohubExec",
 "containerDefinitions":[{"name":"banca","image":"${REPO}:varredura","essential":true,
  "command":${CMD},
  "environment":[{"name":"APP_ENV","value":"production"},{"name":"SCHEMA_BANCO","value":"producao"},{"name":"LOG_LEVEL","value":"warn"}],
  "secrets":[{"name":"DATABASE_URL","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/db/url"},
             {"name":"JWT_SECRET","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/jwt"},
             {"name":"MASTER_KEY","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/master"},
             {"name":"SECRETS_KEY_V1","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/secretsv1"},
             {"name":"OPENAI_API_KEY","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/openai"},
             {"name":"DEEPSEEK_API_KEY","valueFrom":"arn:aws:ssm:${REGIAO}:${CONTA}:parameter/kommohub/deepseek"}],
  "logConfiguration":{"logDriver":"awslogs","options":{"awslogs-group":"/kommohub/api",
   "awslogs-region":"${REGIAO}","awslogs-stream-prefix":"banca"}}}]}
JSON
aws ecs register-task-definition --region "$REGIAO" --cli-input-json "file://$TMP/td.json" >/dev/null

SG=$(aws ecs describe-services --region "$REGIAO" --cluster "$CLUSTER" --services kommohub-api \
  --query 'services[0].networkConfiguration.awsvpcConfiguration.securityGroups[0]' --output text)
SUB=$(aws ecs describe-services --region "$REGIAO" --cluster "$CLUSTER" --services kommohub-api \
  --query 'services[0].networkConfiguration.awsvpcConfiguration.subnets' --output text | tr '\t' ',')

T=$(aws ecs run-task --region "$REGIAO" --cluster "$CLUSTER" --task-definition kommohub-banca \
  --launch-type FARGATE --query 'tasks[0].taskArn' --output text \
  --network-configuration "awsvpcConfiguration={subnets=[$SUB],securityGroups=[$SG],assignPublicIp=ENABLED}")
ID=${T##*/}
echo "task $ID rodando — a banca leva de 10 a 40 minutos; o smoke, 1 a 2."
# O waiter do ECS desiste em 10 minutos; a banca passa disso.
while [ "$(aws ecs describe-tasks --region "$REGIAO" --cluster "$CLUSTER" --tasks "$T" --query 'tasks[0].lastStatus' --output text)" != "STOPPED" ]; do
  sleep 30
done
SAIDA=$(aws ecs describe-tasks --region "$REGIAO" --cluster "$CLUSTER" --tasks "$T" --query 'tasks[0].containers[0].exitCode' --output text)
echo "saída: $SAIDA (0 = ok)"

# A saída inteira, paginada — o tail do CloudWatch corta eventos longos.
LOG="$RAIZ/banca-$(date +%Y%m%d-%H%M).log"
python3 - "$REGIAO" "banca/banca/$ID" "$LOG" <<'PY'
import json, subprocess, sys
regiao, stream, destino = sys.argv[1:4]
token, linhas = None, []
while True:
    cmd = ["aws", "logs", "get-log-events", "--region", regiao, "--log-group-name", "/kommohub/api",
           "--log-stream-name", stream, "--start-from-head", "--output", "json"]
    if token:
        cmd += ["--next-token", token]
    r = json.loads(subprocess.check_output(cmd))
    linhas += [e["message"] for e in r.get("events", [])]
    if r.get("nextForwardToken") == token:
        break
    token = r.get("nextForwardToken")
open(destino, "w").write("\n".join(linhas) + "\n")
print(f"{len(linhas)} linha(s) em {destino}")
PY

if printf '%s\n' "$@" | grep -qx -- '-banca'; then
  HTML="${LOG%.log}.html"
  (cd "$RAIZ" && go run ./cmd/banca-relatorio -entrada "$LOG" -saida "$HTML")
else
  grep -E '^(ok|FALHOU|info|todas)' "$LOG" || cat "$LOG"
fi
