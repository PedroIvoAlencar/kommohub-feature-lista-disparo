# syntax=docker/dockerfile:1
#
# As imagens do KommoHub no servidor próprio (Coolify). Cada alvo espelha o que
# o deploy/economico/publicar.sh monta na AWS — binário estático sobre
# distroless —, mais o relógio, que lá era o EventBridge.
#
# O contexto é a raiz do repositório. O .dockerignore da raiz exclui deploy/,
# então nada deste diretório pode ser copiado: o crontab e os scripts do relógio
# vão embutidos aqui mesmo.

# ---------------------------------------------------------------- build
# O compilador roda na arquitetura de quem builda e gera para a do alvo: no
# servidor (amd64) é a mesma coisa; num Mac arm64, evita compilar emulado.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETARCH
WORKDIR /src
RUN apk add --no-cache ca-certificates git
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    for b in api migrador tick varredura integracao-mercadolivre integracao-olx; do \
      CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w" -o "/out/$b" "./cmd/$b" || exit 1; \
    done

# ---------------------------------------------------------------- api
FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=build /out/api /api
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/api"]

# ---------------------------------------------------------------- migrador
# Roda a cada deploy, antes da api: a mesma ordem do implantar.sh, que migra e
# só depois troca as tasks.
FROM gcr.io/distroless/static-debian12:nonroot AS migrador
COPY --from=build /out/migrador /migrador
USER nonroot:nonroot
ENTRYPOINT ["/migrador"]
CMD ["aplicar"]

# ---------------------------------------------------------------- integrações
# Cada integração é um serviço próprio (docs/decisoes.md §14). A 8080 é a
# porta pública (retorno da autorização e notificações da plataforma); a 8081
# é a do núcleo e nunca ganha domínio. O healthcheck é o próprio binário: a
# imagem não tem shell.
FROM gcr.io/distroless/static-debian12:nonroot AS integracao-mercadolivre
COPY --from=build /out/integracao-mercadolivre /integracao-mercadolivre
USER nonroot:nonroot
EXPOSE 8080 8081
ENTRYPOINT ["/integracao-mercadolivre"]
CMD ["servir"]

FROM gcr.io/distroless/static-debian12:nonroot AS integracao-olx
COPY --from=build /out/integracao-olx /integracao-olx
USER nonroot:nonroot
EXPOSE 8080 8081
ENTRYPOINT ["/integracao-olx"]
CMD ["servir"]

# ---------------------------------------------------------------- relógio
# As imagens distroless não têm shell, então o agendamento mora num contêiner
# próprio: supercronic (cron feito para contêiner, que repassa o ambiente aos
# jobs) com o tick, a varredura e o backup. O rclone copia a mídia; o pg_dump
# tem de ser da mesma versão maior do servidor (18), que só o Alpine 3.24 traz.
FROM alpine:3.24 AS relogio
ARG SUPERCRONIC_VERSION=v0.2.49
ARG SUPERCRONIC_SHA1=e63c11a9726b775a6a11801e81af4f3fb926aa68
RUN apk add --no-cache ca-certificates tzdata rclone postgresql18-client && \
    wget -qO /usr/local/bin/supercronic \
      "https://github.com/aptible/supercronic/releases/download/${SUPERCRONIC_VERSION}/supercronic-linux-amd64" && \
    echo "${SUPERCRONIC_SHA1}  /usr/local/bin/supercronic" | sha1sum -c - && \
    chmod 755 /usr/local/bin/supercronic && \
    adduser -D -H -u 10001 relogio && \
    mkdir -p /backups && chown relogio:relogio /backups
COPY --from=build /out/tick /out/varredura /usr/local/bin/

COPY <<'EOF' /etc/kommohub/crontab
# O tick processa a janela dos últimos 5 minutos: o intervalo daqui e o -janela
# têm de ser iguais, senão disparos de automação de tempo se perdem ou repetem.
# O timeout existe porque um tick travado seguraria o advisory lock e calaria
# todos os seguintes — na AWS, quem matava a task presa era o ECS.
*/5 * * * * timeout 290 tick -janela 5m

# Varredura de duplicatas no modo incremental: as conversas dos últimos 25 min,
# de 20 em 20, para as janelas se sobreporem.
*/20 * * * * timeout 900 varredura -novos 25m -gravar

# Backup de madrugada no horário de Brasília (06:00 UTC = 03:00), quando quase
# nada escreve no banco. A mídia vem depois do banco para não disputar disco.
0 6 * * * timeout 1800 backup-banco
30 6 * * * timeout 3600 backup-midia
EOF

COPY <<'EOF' /usr/local/bin/relogio
#!/bin/sh
# No ensaio da migração o relógio fica parado: com dados reais copiados, um tick
# dispararia automações e cadências de verdade em paralelo com a AWS.
if [ "${RELOGIO:-ligado}" != "ligado" ]; then
  echo "relógio desligado (RELOGIO=${RELOGIO}): nada agendado"
  exec sleep infinity
fi
exec supercronic -passthrough-logs /etc/kommohub/crontab
EOF

COPY <<'EOF' /usr/local/bin/importar-midia
#!/bin/sh
# Copia a mídia do bucket da AWS para o Garage deste servidor, bucket a bucket.
# O rclone e não "aws s3 sync" porque a cópia passa os metadados junto: sem o
# Content-Disposition, o documento que o lead mandou volta a baixar com o nome
# da chave em vez do nome original.
#
# Uso, no terminal do servidor:  docker exec <relogio> importar-midia
# Pode rodar de novo: só copia o que mudou.
#
# Sem ORIGEM_AWS_ACCESS_KEY_ID a leitura é anônima: vale quando o bucket de
# origem libera leitura só para o IP deste servidor (política do bucket na
# AWS, temporária). Assim nenhuma chave da AWS precisa ser digitada aqui.
set -eu
: "${ORIGEM_BUCKET:?defina ORIGEM_BUCKET no ambiente do relogio}"

export RCLONE_CONFIG_ORIGEM_TYPE=s3
export RCLONE_CONFIG_ORIGEM_PROVIDER=AWS
export RCLONE_CONFIG_ORIGEM_REGION="${ORIGEM_AWS_REGION:-sa-east-1}"
export RCLONE_CONFIG_ORIGEM_ENV_AUTH=false
if [ -n "${ORIGEM_AWS_ACCESS_KEY_ID:-}" ]; then
  export RCLONE_CONFIG_ORIGEM_ACCESS_KEY_ID="$ORIGEM_AWS_ACCESS_KEY_ID"
  export RCLONE_CONFIG_ORIGEM_SECRET_ACCESS_KEY="${ORIGEM_AWS_SECRET_ACCESS_KEY:?defina ORIGEM_AWS_SECRET_ACCESS_KEY junto com a chave}"
fi

. /usr/local/lib/kommohub/rclone-garage

rclone copy "origem:${ORIGEM_BUCKET}" "garage:${MIDIA_BUCKET}" --metadata --checksum --transfers 8 --stats-one-line --stats 15s
echo "na origem:"; rclone size "origem:${ORIGEM_BUCKET}"
echo "no Garage:"; rclone size "garage:${MIDIA_BUCKET}"
EOF

COPY <<'EOF' /usr/local/lib/kommohub/rclone-garage
# O remoto "garage" do rclone, para os scripts que leem ou gravam a mídia.
# Dentro da rede do compose o Garage atende por caminho; o endereço público
# (virtual-host) é o que a api assina para o navegador e o uazapi.
export RCLONE_CONFIG_GARAGE_TYPE=s3
export RCLONE_CONFIG_GARAGE_PROVIDER=Other
export RCLONE_CONFIG_GARAGE_ENDPOINT="${GARAGE_INTERNO:-http://garage:3900}"
export RCLONE_CONFIG_GARAGE_REGION="$AWS_REGION"
export RCLONE_CONFIG_GARAGE_FORCE_PATH_STYLE=true
export RCLONE_CONFIG_GARAGE_ACCESS_KEY_ID="$AWS_ACCESS_KEY_ID"
export RCLONE_CONFIG_GARAGE_SECRET_ACCESS_KEY="$AWS_SECRET_ACCESS_KEY"
EOF

COPY <<'EOF' /usr/local/bin/backup-banco
#!/bin/sh
# Dump lógico do banco no volume de backup, guardando os últimos BACKUP_DIAS.
# pg_dump e não cópia do volume: a pasta de um Postgres em funcionamento,
# copiada, não garante um backup que restaure.
#
# Uso avulso:  docker exec <relogio> backup-banco
# Restaurar:   deploy/coolify/README.md, seção "Backup".
set -eu
destino="${BACKUP_DIR:-/backups}/banco"
mkdir -p "$destino"
arquivo="$destino/kommohub-$(date -u +%Y-%m-%dT%H%M).dump"

# Grava com outro nome e só renomeia no fim: um dump interrompido no meio
# nunca se passa por um backup válido na hora de restaurar.
pg_dump --format=custom --no-owner --no-acl --dbname="$DATABASE_URL" --file="$arquivo.parcial"
mv "$arquivo.parcial" "$arquivo"

find "$destino" -name 'kommohub-*.dump' -mtime "+${BACKUP_DIAS:-14}" -delete
find "$destino" -name '*.parcial' -mmin +120 -delete
echo "backup do banco: $(basename "$arquivo") ($(du -h "$arquivo" | cut -f1)); guardados: $(ls "$destino"/kommohub-*.dump | wc -l)"
EOF

COPY <<'EOF' /usr/local/bin/backup-midia
#!/bin/sh
# Cópia incremental da mídia do Garage para o volume de backup.
# "copy" e não "sync": o que for apagado do Garage continua aqui, e é isso que
# protege de exclusão por engano. Não protege de falha do disco — o volume
# está no mesmo servidor.
set -eu
. /usr/local/lib/kommohub/rclone-garage
destino="${BACKUP_DIR:-/backups}/midia"
rclone copy "garage:${MIDIA_BUCKET}" "$destino" --metadata --checksum --transfers 4 --stats-one-line --stats 0
echo "backup da mídia: $(rclone size "$destino" --json | tr -d ' ')"
EOF

RUN chmod 755 /usr/local/bin/relogio /usr/local/bin/importar-midia /usr/local/bin/backup-banco /usr/local/bin/backup-midia
USER relogio
ENTRYPOINT ["/usr/local/bin/relogio"]
