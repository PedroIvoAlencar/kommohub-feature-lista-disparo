#!/usr/bin/env bash
# Liga o HTTPS no ALB depois que o certificado ACM ficar ISSUED.
#
# Espera a validação (que depende de um CNAME no DNS do domínio — ver README),
# cria o listener 443 com o certificado e transforma o listener 80 em redirect
# permanente para o 443. Idempotente.
#
# Uso: ./https.sh kommohub.dakza.cloud
set -euo pipefail
DOMINIO=${1:?informe o domínio (ex.: kommohub.dakza.cloud)}
REGIAO=${REGIAO:-sa-east-1}

CERT=$(aws acm list-certificates --region "$REGIAO" \
  --query "CertificateSummaryList[?DomainName=='$DOMINIO'].CertificateArn | [0]" --output text)
[ "$CERT" = "None" ] && { echo "nenhum certificado para $DOMINIO nesta região"; exit 1; }

echo "aguardando o certificado ficar ISSUED (depende do CNAME de validação no DNS)…"
aws acm wait certificate-validated --region "$REGIAO" --certificate-arn "$CERT"

ALB=$(aws elbv2 describe-load-balancers --region "$REGIAO" --names kommohub \
  --query 'LoadBalancers[0].LoadBalancerArn' --output text)

# A porta 443 no security group do ALB. O subir.sh abre só a 80, porque quando
# ele roda ainda não há certificado — e sem esta linha o listener 443 nasce
# perfeito e inalcançável: o redirect do 80 responde 301, o DNS resolve, o
# certificado está ISSUED, e o navegador só fica esperando até estourar.
SG_ALB=$(aws ec2 describe-security-groups --region "$REGIAO" --filters Name=group-name,Values=kh-alb \
  --query 'SecurityGroups[0].GroupId' --output text)
aws ec2 authorize-security-group-ingress --region "$REGIAO" --group-id "$SG_ALB" \
  --protocol tcp --port 443 --cidr 0.0.0.0/0 >/dev/null 2>&1 || true
TG_WEB=$(aws elbv2 describe-target-groups --region "$REGIAO" --names kh-web \
  --query 'TargetGroups[0].TargetGroupArn' --output text)
TG_API=$(aws elbv2 describe-target-groups --region "$REGIAO" --names kh-api \
  --query 'TargetGroups[0].TargetGroupArn' --output text)

# 443: painel por padrão, /api/* para a API — o mesmo roteamento do 80.
LIS443=$(aws elbv2 describe-listeners --region "$REGIAO" --load-balancer-arn "$ALB" \
  --query "Listeners[?Port==\`443\`].ListenerArn | [0]" --output text)
if [ "$LIS443" = "None" ]; then
  LIS443=$(aws elbv2 create-listener --region "$REGIAO" --load-balancer-arn "$ALB" \
    --protocol HTTPS --port 443 --certificates "CertificateArn=$CERT" \
    --ssl-policy ELBSecurityPolicy-TLS13-1-2-2021-06 \
    --default-actions "Type=forward,TargetGroupArn=$TG_WEB" \
    --query 'Listeners[0].ListenerArn' --output text)
  aws elbv2 create-rule --region "$REGIAO" --listener-arn "$LIS443" --priority 10 \
    --conditions Field=path-pattern,Values='/api/*' \
    --actions "Type=forward,TargetGroupArn=$TG_API" >/dev/null
  echo "listener 443 criado"
else
  echo "listener 443 já existia"
fi

# 80 vira redirect: senha e token não devem trafegar em claro.
LIS80=$(aws elbv2 describe-listeners --region "$REGIAO" --load-balancer-arn "$ALB" \
  --query "Listeners[?Port==\`80\`].ListenerArn | [0]" --output text)
aws elbv2 modify-listener --region "$REGIAO" --listener-arn "$LIS80" \
  --default-actions 'Type=redirect,RedirectConfig={Protocol=HTTPS,Port=443,StatusCode=HTTP_301}' >/dev/null
# A regra /api/* do listener 80 não faz mais sentido com o redirect.
for r in $(aws elbv2 describe-rules --region "$REGIAO" --listener-arn "$LIS80" \
    --query 'Rules[?Priority!=`default`].RuleArn' --output text); do
  aws elbv2 delete-rule --region "$REGIAO" --rule-arn "$r" >/dev/null
done
echo "80 → 443 (301)"

echo
echo "pronto: https://$DOMINIO"
