#!/usr/bin/env bash
# Compila e publica as cinco imagens no ECR desta conta (api, tick, varredura,
# migrador e o painel).
#
# Sem Docker: crane empilha o binário sobre uma base distroless. É o mesmo
# método usado na produção atual — ver o README deste diretório.
set -euo pipefail
REGIAO=${REGIAO:-sa-east-1}
CONTA=$(aws sts get-caller-identity --query Account --output text)
REPO="${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com/kommohub"
RAIZ=$(cd "$(dirname "$0")/../.." && pwd)
TMP=$(mktemp -d)
export DOCKER_CONFIG="$TMP/dockercfg"; mkdir -p "$DOCKER_CONFIG"

cd "$RAIZ"
aws ecr get-login-password --region "$REGIAO" |
  crane auth login "${CONTA}.dkr.ecr.${REGIAO}.amazonaws.com" --username AWS --password-stdin

for b in api tick varredura migrador; do
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$TMP/$b" "./cmd/$b"
  chmod 755 "$TMP/$b"; tar -cf "$TMP/$b.tar" -C "$TMP" "$b"
  crane append --platform linux/amd64 -b gcr.io/distroless/static-debian12:nonroot \
    -f "$TMP/$b.tar" -t "${REPO}:${b}-tmp" >/dev/null
  crane mutate "${REPO}:${b}-tmp" --entrypoint "/$b" --user nonroot:nonroot -t "${REPO}:${b}" >/dev/null
  echo "  $b → $(crane digest ${REPO}:${b})"
done

# O painel é o dist do Vite servido por nginx. O nginx.conf tem de ir junto:
# é ele que responde /healthz, que é o health check do target group.
(cd web && npm run build >/dev/null)
mkdir -p "$TMP/web/usr/share/nginx/html" "$TMP/web/etc/nginx/conf.d"
cp -R web/dist/* "$TMP/web/usr/share/nginx/html/"
cp web/nginx.conf "$TMP/web/etc/nginx/conf.d/default.conf"
# A landing page viaja na MESMA imagem do painel: um serviço, um deploy, e a
# raiz do domínio deixa de ser uma tela de login para quem ainda não é cliente.
mkdir -p "$TMP/web/usr/share/nginx/html/lp"
cp -R marketing/* "$TMP/web/usr/share/nginx/html/lp/"
tar -cf "$TMP/web.tar" -C "$TMP/web" usr etc
crane append --platform linux/amd64 -b nginx:1.29-alpine -f "$TMP/web.tar" -t "${REPO}:web" >/dev/null
echo "  web → $(crane digest ${REPO}:web)"
rm -rf "$TMP"
