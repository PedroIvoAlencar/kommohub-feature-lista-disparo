#!/usr/bin/env bash
# Põe uma instalação em dia com o que os anexos das conversas precisam.
#
#   PERFIL=default ./politica-midia.sh            ensaio: mostra o que está e o que mudaria
#   PERFIL=default ./politica-midia.sh --aplicar  aplica
#
# Duas coisas, as duas fora do deploy de imagem:
#
#   1. A política `midia` do papel da task (kommohubTask) ganha a pasta
#      anexos/. O subir.sh só roda na criação da instalação, e a política é
#      explícita por pasta de propósito (uma pasta nova no código não ganha
#      permissão sozinha) — então instalação antiga precisa desta reaplicação,
#      ou todo anexo morre em AccessDenied.
#
#   2. O tempo ocioso do ALB sobe para 300 s. Enviar 3 arquivos é subir até
#      48 MB e depois esperar o provedor baixar cada um; nesse meio a API não
#      manda byte nenhum ao navegador, e o padrão de 60 s do ALB cortaria o
#      envio que deu certo com um 504.
#
# O padrão é ENSAIO, como no frota.sh: a política é de produção, e ver antes é
# o que impede aplicar na conta errada — o número da conta aparece no topo.
set -euo pipefail

PERFIL=${PERFIL:-default}
REGIAO=${REGIAO:-sa-east-1}
CLUSTER=${CLUSTER:-kommohub}
SERVICO_API=${SERVICO_API:-kommohub-api}
ALB_NOME=${ALB_NOME:-kommohub}
OCIOSO=300
APLICAR=0
[ "${1:-}" = "--aplicar" ] && APLICAR=1

aws_() { aws --profile "$PERFIL" --region "$REGIAO" "$@"; }

CONTA=$(aws_ sts get-caller-identity --query Account --output text)
echo "== conta $CONTA (perfil $PERFIL) · $([ $APLICAR = 1 ] && echo APLICANDO || echo ensaio) =="

# O bucket é o que a API usa de fato — lido da task em produção, não deduzido.
TD=$(aws_ ecs describe-services --cluster "$CLUSTER" --services "$SERVICO_API" --query 'services[0].taskDefinition' --output text)
BUCKET=$(aws_ ecs describe-task-definition --task-definition "$TD" \
  --query "taskDefinition.containerDefinitions[0].environment[?name=='MIDIA_BUCKET'].value | [0]" --output text)
if [ -z "$BUCKET" ] || [ "$BUCKET" = "None" ]; then
  echo "a API desta conta não tem MIDIA_BUCKET: sem armazenamento não há anexo — nada a fazer"
  exit 1
fi
echo "bucket: $BUCKET"

POLITICA="{
  \"Version\": \"2012-10-17\",
  \"Statement\": [{
    \"Effect\": \"Allow\",
    \"Action\": [\"s3:PutObject\", \"s3:GetObject\", \"s3:DeleteObject\"],
    \"Resource\": [
      \"arn:aws:s3:::${BUCKET}/produtos/*\",
      \"arn:aws:s3:::${BUCKET}/audios/*\",
      \"arn:aws:s3:::${BUCKET}/anexos/*\"
    ]
  }]
}"

echo "-- política midia do kommohubTask, hoje:"
aws_ iam get-role-policy --role-name kommohubTask --policy-name midia \
  --query 'PolicyDocument.Statement[].Resource' --output text 2>/dev/null | tr '\t' '\n' | sed 's/^/   /' ||
  echo "   (não existe)"

ALB=$(aws_ elbv2 describe-load-balancers --names "$ALB_NOME" --query 'LoadBalancers[0].LoadBalancerArn' --output text)
ATUAL=$(aws_ elbv2 describe-load-balancer-attributes --load-balancer-arn "$ALB" \
  --query "Attributes[?Key=='idle_timeout.timeout_seconds'].Value | [0]" --output text)
echo "-- tempo ocioso do ALB $ALB_NOME, hoje: ${ATUAL}s"

if [ $APLICAR = 0 ]; then
  echo "== ensaio: aplicaria a política com produtos/, audios/ e anexos/, e o ALB com ${OCIOSO}s. Rode com --aplicar =="
  exit 0
fi

aws_ iam put-role-policy --role-name kommohubTask --policy-name midia --policy-document "$POLITICA"
aws_ elbv2 modify-load-balancer-attributes --load-balancer-arn "$ALB" \
  --attributes Key=idle_timeout.timeout_seconds,Value=$OCIOSO >/dev/null
echo "-- depois:"
aws_ iam get-role-policy --role-name kommohubTask --policy-name midia \
  --query 'PolicyDocument.Statement[].Resource' --output text | tr '\t' '\n' | sed 's/^/   /'
aws_ elbv2 describe-load-balancer-attributes --load-balancer-arn "$ALB" \
  --query "Attributes[?Key=='idle_timeout.timeout_seconds'].Value | [0]" --output text | sed 's/^/   ALB: /;s/$/s/'
echo "== aplicado =="
