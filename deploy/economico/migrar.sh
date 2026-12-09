#!/usr/bin/env bash
# Roda o migrador numa instalação, como task Fargate dentro da VPC dela.
#
#   ./migrar.sh status     o que já rodou e o que falta (não muda nada)
#   ./migrar.sh aplicar    aplica as pendentes; sai com erro se uma falhar
#
# A task do migrador nasce da task definition da PRÓPRIA API da instalação: a
# mesma rede, o mesmo papel de execução, o mesmo segredo de banco — só a imagem
# (:migrador) e o comando mudam. Assim o script serve a qualquer pilha da frota
# (a enxuta e a da agência têm nomes de parâmetro e de rede diferentes) sem
# precisar saber de nenhum deles. Dos segredos da API, só vão os do banco: o
# migrador não precisa de JWT nem de chave mestra, e não deve recebê-los.
#
# Variáveis (os padrões são os da pilha enxuta, na conta do perfil default):
#   PERFIL=default  REGIAO=sa-east-1  CLUSTER=kommohub  SERVICO_API=kommohub-api
#   TAG_MIGRADOR=migrador
#   MIGRADOR_ORIGEM  vai para aplicada_por (o frota.sh preenche)
#   MOSTRAR_TD=1     só imprime a task definition que registraria, e sai
set -euo pipefail
PERFIL=${PERFIL:-default}
REGIAO=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub}
SERVICO_API=${SERVICO_API:-kommohub-api}
TAG_MIGRADOR=${TAG_MIGRADOR:-migrador}
COMANDO=${1:-status}
case "$COMANDO" in status|aplicar) ;; *) echo "uso: $0 status|aplicar"; exit 2 ;; esac

aws_() { aws --profile "$PERFIL" --region "$REGIAO" "$@"; }
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

aws_ ecs describe-services --cluster "$CLUSTER" --services "$SERVICO_API" \
  --query 'services[0]' --output json > "$TMP/servico.json"
TD_API=$(python3 -c 'import json,sys; s=json.load(open(sys.argv[1])); print((s or {}).get("taskDefinition",""))' "$TMP/servico.json")
[ -n "$TD_API" ] || { echo "o serviço $SERVICO_API não existe no cluster $CLUSTER"; exit 1; }
aws_ ecs describe-task-definition --task-definition "$TD_API" --query taskDefinition --output json > "$TMP/api.json"

ORIGEM=${MIGRADOR_ORIGEM:-"migrar.sh $(whoami)@$(hostname -s) $(date -u +%Y-%m-%dT%H:%MZ)"}
python3 - "$TMP" "$TAG_MIGRADOR" "$COMANDO" "$ORIGEM" <<'PY'
import json, sys
tmp, tag, comando, origem = sys.argv[1:5]
api = json.load(open(f"{tmp}/api.json"))
c = api["containerDefinitions"][0]

imagem = c["image"].split("@")[0]
repo = imagem.rsplit(":", 1)[0] if ":" in imagem.rsplit("/", 1)[-1] else imagem

do_banco = {"DATABASE_URL", "MIGRATIONS_URL"}
segredos = [s for s in c.get("secrets", []) if s["name"] in do_banco]
ambiente = [e for e in c.get("environment", []) if e["name"] in do_banco]
if not segredos and not ambiente:
    sys.exit("a task da API não tem DATABASE_URL nem MIGRATIONS_URL — não sei onde está o banco")
ambiente.append({"name": "MIGRADOR_ORIGEM", "value": origem})

log = json.loads(json.dumps(c.get("logConfiguration") or {}))
if log.get("logDriver") != "awslogs":
    sys.exit("a task da API não manda log para o CloudWatch (awslogs) — a saída do migrador se perderia")
log["options"]["awslogs-stream-prefix"] = "migrador"

td = {
    "family": api["family"] + "-migrador",
    "networkMode": api.get("networkMode", "awsvpc"),
    "requiresCompatibilities": ["FARGATE"],
    "cpu": "256", "memory": "512",
    "executionRoleArn": api["executionRoleArn"],
    "containerDefinitions": [{
        "name": "migrador", "image": f"{repo}:{tag}", "essential": True,
        "command": [comando],
        "environment": ambiente, "secrets": segredos,
        "logConfiguration": log,
    }],
}
json.dump(td, open(f"{tmp}/td.json", "w"), indent=1)
json.dump(log["options"], open(f"{tmp}/log.json", "w"))
s = json.load(open(f"{tmp}/servico.json"))
json.dump(s["networkConfiguration"], open(f"{tmp}/rede.json", "w"))
PY

if [ "${MOSTRAR_TD:-}" = 1 ]; then
  cat "$TMP/td.json"; echo; echo "rede: $(cat "$TMP/rede.json")"; exit 0
fi

FAMILIA=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["family"])' "$TMP/td.json")
aws_ ecs register-task-definition --cli-input-json "file://$TMP/td.json" >/dev/null
T=$(aws_ ecs run-task --cluster "$CLUSTER" --task-definition "$FAMILIA" --launch-type FARGATE \
  --network-configuration "file://$TMP/rede.json" --query 'tasks[0].taskArn' --output text)
[ -n "$T" ] && [ "$T" != "None" ] || { echo "a task do migrador não subiu"; exit 1; }
ID=${T##*/}
echo "migrador ($COMANDO) · $CLUSTER · task $ID"

# O waiter do ECS desiste em 10 minutos; uma migration grande pode passar disso.
limite=$(( $(date +%s) + 25*60 ))
while :; do
  estado=$(aws_ ecs describe-tasks --cluster "$CLUSTER" --tasks "$T" --query 'tasks[0].lastStatus' --output text)
  [ "$estado" = "STOPPED" ] && break
  [ "$(date +%s)" -gt "$limite" ] && { echo "o migrador não terminou em 25 minutos — confira a task $ID"; exit 1; }
  sleep 10
done
SAIDA=$(aws_ ecs describe-tasks --cluster "$CLUSTER" --tasks "$T" --query 'tasks[0].containers[0].exitCode' --output text)
MOTIVO=$(aws_ ecs describe-tasks --cluster "$CLUSTER" --tasks "$T" --query 'tasks[0].stoppedReason' --output text)

# A saída inteira, paginada. Sem ela o deploy diria "falhou" sem dizer onde.
python3 - "$PERFIL" "$TMP/log.json" "migrador/migrador/$ID" <<'PY' || true
import json, subprocess, sys
perfil, arq, stream = sys.argv[1:4]
o = json.load(open(arq))
token = None
for _ in range(6):
    cmd = ["aws", "--profile", perfil, "--region", o["awslogs-region"], "logs", "get-log-events",
           "--log-group-name", o["awslogs-group"], "--log-stream-name", stream, "--start-from-head", "--output", "json"]
    if token:
        cmd += ["--next-token", token]
    try:
        r = json.loads(subprocess.check_output(cmd, stderr=subprocess.DEVNULL))
    except subprocess.CalledProcessError:
        break
    for e in r.get("events", []):
        print("  | " + e["message"])
    if r.get("nextForwardToken") == token:
        break
    token = r.get("nextForwardToken")
PY

if [ "$SAIDA" = "0" ]; then
  echo "migrador: ok"
  exit 0
fi
echo "migrador: FALHOU (saída ${SAIDA}; ${MOTIVO})"
exit 1
