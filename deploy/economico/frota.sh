#!/usr/bin/env bash
# Publica e atualiza TODAS as instalações do KommoHub de uma vez.
#
# Cada cliente vive numa conta AWS própria (ver clientes.conf). O binário é
# compilado UMA vez e a mesma imagem vai para o ECR de cada conta — assim o que
# roda em todo mundo é literalmente o mesmo bit, verificável por digest.
#
#   ./frota.sh status                 estado de cada instalação (só leitura)
#   ./frota.sh publicar --aplicar     compila e publica as imagens em cada conta
#   ./frota.sh deploy   --aplicar     aplica as migrations, troca as tasks e espera estabilizar
#   ./frota.sh tudo     --aplicar     publicar + deploy
#
#   --so <nome[,nome]>   escolhe os clientes na linha de comando
#   --todos              todos os clientes, sem perguntar
#   --aplicar            executa de verdade (o padrão é ENSAIO: nada muda)
#
# Sem --so e sem --todos, o script PERGUNTA em quais contas trabalhar e mostra a
# lista numerada. Escolher na hora é melhor do que decorar nomes: o número da
# conta AWS aparece do lado, e é ele que diz de qual cliente se trata.
#
# O padrão ser ensaio não é zelo decorativo: `deploy` troca a task de produção
# de clientes reais, e a lista inclui a agência. Ver o plano antes é o que
# impede o deploy certo na conta errada.
set -uo pipefail

AQUI=$(cd "$(dirname "$0")" && pwd)
RAIZ=$(cd "$AQUI/../.." && pwd)
LISTA="${LISTA:-$AQUI/clientes.conf}"

COMANDO=${1:-status}; shift || true
APLICAR=0
FILTRO=""
TODOS=0
while [ $# -gt 0 ]; do
  case "$1" in
    --aplicar) APLICAR=1 ;;
    --todos) TODOS=1 ;;
    --so) FILTRO="${2:-}"; shift ;;
    *) echo "opção desconhecida: $1"; exit 2 ;;
  esac
  shift
done

[ -f "$LISTA" ] || { echo "não achei $LISTA"; exit 1; }

# ---------------------------------------------------------------- leitura
# todas_as_linhas devolve as linhas válidas da tabela, na ordem do arquivo.
todas_as_linhas() {
  awk '/^[[:space:]]*#/ || /^[[:space:]]*$/ { next } { print }' "$LISTA"
}

# clientes devolve só as escolhidas. FILTRO é preenchido pela linha de comando
# (--so) ou pelo menu; vazio com --todos significa todas.
clientes() {
  awk -v filtro="$FILTRO" '
    /^[[:space:]]*#/ || /^[[:space:]]*$/ { next }
    {
      if (filtro == "") { print; next }
      n = split(filtro, alvos, ",")
      for (i = 1; i <= n; i++) if ($1 == alvos[i]) { print; next }
    }' "$LISTA"
}

# ---------------------------------------------------------------- escolha
# escolher mostra a tabela numerada e pergunta em quais contas trabalhar.
#
# Só pergunta quando há um humano do outro lado (stdin é terminal). Chamada por
# cron ou por outro script segue reto com todas — perguntar ali seria travar
# para sempre esperando uma resposta que não vem.
escolher() {
  [ -n "$FILTRO" ] && return 0
  [ "$TODOS" = 1 ] && return 0
  if [ ! -t 0 ]; then
    echo "(sem terminal: seguindo com todos os clientes)"
    return 0
  fi

  local nomes=() i=1
  echo "== clientes em $LISTA =="
  while read -r nome conta perfil regiao dominio resto; do
    nomes+=("$nome")
    printf "  %2d) %-14s conta %-14s %s\n" "$i" "$nome" "$conta" "$dominio"
    i=$((i+1))
  done < <(todas_as_linhas)

  echo
  echo "Quais contas? números separados por vírgula (ex.: 1,3), 'todos', ou Enter para sair."
  printf "> "
  local resposta; read -r resposta
  resposta=$(echo "$resposta" | tr -d ' ')

  case "$resposta" in
    "") echo "nada escolhido — saindo."; exit 0 ;;
    todos|TODOS|t|*[Tt]odas) return 0 ;;
  esac

  local escolhidos=()
  local IFS=,
  for item in $resposta; do
    case "$item" in
      ''|*[!0-9]*) echo "'$item' não é um número da lista."; exit 2 ;;
    esac
    if [ "$item" -lt 1 ] || [ "$item" -gt "${#nomes[@]}" ]; then
      echo "$item está fora da lista (1 a ${#nomes[@]})."; exit 2
    fi
    escolhidos+=("${nomes[$((item-1))]}")
  done
  FILTRO=$(IFS=,; echo "${escolhidos[*]}")
  echo
}

escolher

total=$(clientes | wc -l | tr -d ' ')
[ "$total" -gt 0 ] || { echo "nenhum cliente casa com ${FILTRO:-(todos)}"; exit 1; }

modo="ENSAIO (nada muda)"
[ "$APLICAR" = 1 ] && modo="APLICANDO"
echo "== frota: $COMANDO — $total cliente(s) — $modo =="
echo

# ---------------------------------------------------------------- confirmação
# Com --aplicar num comando que muda produção, o script repete em voz alta o que
# vai fazer e espera um "sim" digitado. É a última chance de ver que o cliente
# da lista não é o que se tinha em mente.
confirmar() {
  case "$COMANDO" in deploy|tudo) ;; *) return 0 ;; esac
  [ "$APLICAR" = 1 ] || return 0
  [ -t 0 ] || return 0

  echo "Vai trocar a task RODANDO destes clientes:"
  clientes | while read -r nome conta perfil regiao dominio resto; do
    printf "  · %-14s conta %-14s %s\n" "$nome" "$conta" "$dominio"
  done
  printf "\nConfirma? digite 'sim': "
  local ok; read -r ok
  [ "$ok" = "sim" ] || { echo "cancelado."; exit 0; }
  echo
}
confirmar

# ---------------------------------------------------------------- helpers
# conferir_conta valida o perfil contra o id de conta da tabela e devolve "" se
# não bater. Perfil do AWS CLI é apelido local: 'default' pode passar a apontar
# para outra conta sem aviso, e aí um deploy inocente vai para o cliente errado.
# O id da conta não muda, então é ele que manda.
conferir_conta() {
  local perfil=$1 esperada=$2 achada
  achada=$(aws sts get-caller-identity --profile "$perfil" --query Account --output text 2>/dev/null)
  [ -z "$achada" ] && { echo "perfil '$perfil' não configurado ou sem acesso"; return 1; }
  [ "$achada" != "$esperada" ] && { echo "perfil '$perfil' aponta para a conta $achada, e a tabela diz $esperada"; return 1; }
  return 0
}

# saude_de bate no domínio público. Não precisa de credencial nenhuma — dá para
# saber que um cliente está no ar mesmo sem o perfil configurado.
saude_de() {
  [ "$1" = "-" ] && { echo "-"; return; }
  local c
  c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 "https://$1/api/healthz" 2>/dev/null)
  [ "$c" = "000" ] && c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 "http://$1/api/healthz" 2>/dev/null)
  echo "$c"
}

# ---------------------------------------------------------------- status
cmd_status() {
  printf "  %-12s %-14s %-16s %-6s %s\n" CLIENTE CONTA SERVIÇOS SAÚDE DIGEST-API
  clientes | while read -r nome conta perfil regiao dominio cluster sapi sweb repo tapi tweb; do
    saude=$(saude_de "$dominio")
    if ! motivo=$(conferir_conta "$perfil" "$conta"); then
      printf "  %-12s %-14s %-16s %-6s %s\n" "$nome" "$conta" "sem acesso" "$saude" "$motivo"
      continue
    fi
    contagens=$(aws ecs describe-services --profile "$perfil" --region "$regiao" --cluster "$cluster" \
      --services "$sapi" "$sweb" --query 'services[].[serviceName,runningCount]' --output text 2>/dev/null)
    api=$(echo "$contagens" | awk -v s="$sapi" '$1==s{print $2}')
    web=$(echo "$contagens" | awk -v s="$sweb" '$1==s{print $2}')
    tarefas=$(aws ecs list-tasks --profile "$perfil" --region "$regiao" --cluster "$cluster" \
      --service-name "$sapi" --desired-status RUNNING --query 'taskArns[]' --output text 2>/dev/null)
    digest="-"
    [ -n "$tarefas" ] && digest=$(aws ecs describe-tasks --profile "$perfil" --region "$regiao" \
      --cluster "$cluster" --tasks $tarefas --query 'tasks[0].containers[0].imageDigest' --output text 2>/dev/null)
    # Serviço sem contagem é serviço que não existe com esse nome no cluster —
    # nome errado na tabela some silenciosamente se isso virar "0".
    printf "  %-12s %-14s api=%-4s web=%-4s %-6s %s\n" \
      "$nome" "$conta" "${api:-ausente}" "${web:-ausente}" "$saude" "${digest:0:19}"
  done
}

# ---------------------------------------------------------------- publicar
# Compila UMA vez e empurra a mesma imagem para o ECR de cada conta.
cmd_publicar() {
  local tmp; tmp=$(mktemp -d)
  if [ "$APLICAR" = 1 ]; then
    echo "compilando (uma vez para toda a frota)…"
    (cd "$RAIZ" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$tmp/api" ./cmd/api) || return 1
    (cd "$RAIZ" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$tmp/tick" ./cmd/tick) || return 1
    (cd "$RAIZ" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$tmp/varredura" ./cmd/varredura) || return 1
    (cd "$RAIZ" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$tmp/migrador" ./cmd/migrador) || return 1
    (cd "$RAIZ/web" && npm run build >/dev/null) || return 1
    mkdir -p "$tmp/web/usr/share/nginx/html" "$tmp/web/etc/nginx/conf.d"
    cp -R "$RAIZ/web/dist/"* "$tmp/web/usr/share/nginx/html/"
    # O nginx.conf tem de ir junto: é ele que responde /healthz, o health check
    # do target group. Sem ele a task sobe e o ECS a mata em ciclo.
    cp "$RAIZ/web/nginx.conf" "$tmp/web/etc/nginx/conf.d/default.conf"
    # A LP mora em /lp dentro da imagem para não disputar o index.html com o
    # dist do painel — mesmo passo do publicar.sh. Sem esta cópia o nginx novo
    # (raiz → /lp/index.html) responde 404 na porta da frente do cliente.
    mkdir -p "$tmp/web/usr/share/nginx/html/lp"
    cp -R "$RAIZ/marketing/"* "$tmp/web/usr/share/nginx/html/lp/"
    for b in api tick varredura migrador; do chmod 755 "$tmp/$b"; tar -cf "$tmp/$b.tar" -C "$tmp" "$b"; done
    tar -cf "$tmp/web.tar" -C "$tmp/web" usr etc
    echo "binários prontos"
  fi

  local pids=() saidas=()
  while read -r nome conta perfil regiao dominio cluster sapi sweb repo tapi tweb; do
    local saida="$tmp/$nome.log"; saidas+=("$nome:$saida")
    (
      motivo=$(conferir_conta "$perfil" "$conta") || { echo "$motivo"; exit 1; }
      registro="$conta.dkr.ecr.$regiao.amazonaws.com"
      echo "conta $conta · $registro/$repo"
      [ "$APLICAR" = 0 ] && { echo "(ensaio) publicaria $tapi, $tweb, tick, varredura e migrador"; exit 0; }

      export DOCKER_CONFIG="$tmp/dockercfg-$nome"; mkdir -p "$DOCKER_CONFIG"
      aws ecr get-login-password --profile "$perfil" --region "$regiao" \
        | crane auth login "$registro" --username AWS --password-stdin >/dev/null 2>&1 || { echo "login no ECR falhou"; exit 1; }

      for par in "api:/api:$tapi" "tick:/tick:tick" "varredura:/varredura:varredura" "migrador:/migrador:migrador"; do
        bin="${par%%:*}"; resto="${par#*:}"; ep="${resto%%:*}"; tag="${resto#*:}"
        crane append --platform linux/amd64 -b gcr.io/distroless/static-debian12:nonroot \
          -f "$tmp/$bin.tar" -t "$registro/$repo:$bin-tmp" >/dev/null 2>&1 || { echo "append de $bin falhou"; exit 1; }
        crane mutate "$registro/$repo:$bin-tmp" --entrypoint "$ep" --user nonroot:nonroot \
          -t "$registro/$repo:$tag" >/dev/null 2>&1 || { echo "mutate de $bin falhou"; exit 1; }
        echo "  $tag → $(crane digest "$registro/$repo:$tag")"
      done
      crane append --platform linux/amd64 -b nginx:1.29-alpine -f "$tmp/web.tar" \
        -t "$registro/$repo:$tweb" >/dev/null 2>&1 || { echo "append do web falhou"; exit 1; }
      echo "  $tweb → $(crane digest "$registro/$repo:$tweb")"
    ) >"$saida" 2>&1 &
    pids+=($!)
  done < <(clientes)

  local falhas=0
  for p in "${pids[@]}"; do wait "$p" || falhas=$((falhas+1)); done
  for s in "${saidas[@]}"; do
    echo "── ${s%%:*}"; sed 's/^/   /' "${s#*:}"
  done
  rm -rf "$tmp"
  return $falhas
}

# ---------------------------------------------------------------- deploy
cmd_deploy() {
  local tmp; tmp=$(mktemp -d)
  local pids=() saidas=()
  while read -r nome conta perfil regiao dominio cluster sapi sweb repo tapi tweb; do
    local saida="$tmp/$nome.log"; saidas+=("$nome:$saida")
    (
      motivo=$(conferir_conta "$perfil" "$conta") || { echo "$motivo"; exit 1; }
      registro="$conta.dkr.ecr.$regiao.amazonaws.com"
      echo "conta $conta · cluster $cluster"

      # Confere que os dois serviços existem com esse nome ANTES de mandar
      # trocar qualquer coisa: nome errado na tabela vira erro aqui, não meio
      # deploy feito.
      existentes=$(aws ecs describe-services --profile "$perfil" --region "$regiao" --cluster "$cluster" \
        --services "$sapi" "$sweb" --query 'services[?status==`ACTIVE`].serviceName' --output text 2>/dev/null)
      for s in "$sapi" "$sweb"; do
        echo "$existentes" | tr '\t' '\n' | grep -qx "$s" || { echo "serviço '$s' não existe (ativo) no cluster $cluster"; exit 1; }
      done

      # O digest esperado é lido ANTES de mandar trocar: é contra ele que se
      # confere o que ficou rodando. Sem isso, um push que falhou em silêncio
      # passa por deploy bem-sucedido (já aconteceu).
      export DOCKER_CONFIG="$tmp/dockercfg-$nome"; mkdir -p "$DOCKER_CONFIG"
      aws ecr get-login-password --profile "$perfil" --region "$regiao" \
        | crane auth login "$registro" --username AWS --password-stdin >/dev/null 2>&1
      esperado=$(crane digest "$registro/$repo:$tapi" 2>/dev/null)
      [ -n "$esperado" ] || { echo "tag '$tapi' não existe em $repo — publique antes"; exit 1; }

      # As migrations vêm ANTES da troca: a API nova pode depender de coluna
      # que só a migration cria, e a antiga — que segue no ar até a troca —
      # convive com schema aditivo. Migration que falha para o deploy DESTA
      # conta, com a API antiga intacta.
      crane digest "$registro/$repo:migrador" >/dev/null 2>&1 \
        || { echo "a imagem :migrador não existe em $repo — publique antes"; exit 1; }
      migrar() {
        PERFIL="$perfil" REGIAO="$regiao" CLUSTER="$cluster" SERVICO_API="$sapi" \
          MIGRADOR_ORIGEM="frota $1 $nome $(date -u +%Y-%m-%dT%H:%MZ)" "$AQUI/migrar.sh" "$1"
      }

      if [ "$APLICAR" = 0 ]; then
        migrar status || { echo "(ensaio) o status do migrador falhou — o deploy pararia aqui"; exit 1; }
        echo "(ensaio) aplicaria as pendentes acima e trocaria $sapi e $sweb pelas tags $tapi/$tweb"
        echo "(ensaio) digest que passaria a rodar na api: ${esperado:0:19}"
        exit 0
      fi

      migrar aplicar || { echo "  as migrations FALHARAM — as tasks NÃO foram trocadas; a API antiga segue no ar"; exit 1; }

      for s in "$sapi" "$sweb"; do
        aws ecs update-service --profile "$perfil" --region "$regiao" --cluster "$cluster" \
          --service "$s" --force-new-deployment >/dev/null 2>&1 || { echo "update de $s falhou"; exit 1; }
      done
      echo "  troca disparada; aguardando estabilizar…"
      aws ecs wait services-stable --profile "$perfil" --region "$regiao" --cluster "$cluster" \
        --services "$sapi" "$sweb" 2>/dev/null || { echo "  NÃO estabilizou no tempo esperado"; exit 1; }

      tarefas=$(aws ecs list-tasks --profile "$perfil" --region "$regiao" --cluster "$cluster" \
        --service-name "$sapi" --desired-status RUNNING --query 'taskArns[]' --output text 2>/dev/null)
      rodando=$(aws ecs describe-tasks --profile "$perfil" --region "$regiao" --cluster "$cluster" \
        --tasks $tarefas --query 'tasks[0].containers[0].imageDigest' --output text 2>/dev/null)
      if [ -n "$esperado" ] && [ "$rodando" != "$esperado" ]; then
        echo "  DIGEST DIVERGE — rodando $rodando, esperado $esperado"; exit 1
      fi
      echo "  digest confere: ${rodando:0:19}"

      if [ "$dominio" != "-" ]; then
        cod=$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 "https://$dominio/api/healthz" 2>/dev/null)
        [ "$cod" = "000" ] && cod=$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 "http://$dominio/api/healthz")
        echo "  /api/healthz → $cod"
        [ "$cod" = "200" ] || exit 1
      fi
    ) >"$saida" 2>&1 &
    pids+=($!)
  done < <(clientes)

  local falhas=0 i=0
  for p in "${pids[@]}"; do wait "$p" || falhas=$((falhas+1)); i=$((i+1)); done
  for s in "${saidas[@]}"; do
    echo "── ${s%%:*}"; sed 's/^/   /' "${s#*:}"
  done
  rm -rf "$tmp"
  echo
  if [ "$APLICAR" = 0 ]; then
    echo "== ensaio: nada foi trocado. Repita com --aplicar =="
  elif [ "$falhas" -gt 0 ]; then
    echo "== $falhas de $total cliente(s) FALHARAM — os demais estão no ar =="
  else
    echo "== $total cliente(s) atualizados =="
  fi
  return $falhas
}

case "$COMANDO" in
  status)   cmd_status ;;
  publicar) cmd_publicar ;;
  deploy)   cmd_deploy ;;
  tudo)     cmd_publicar && cmd_deploy ;;
  *) echo "uso: $0 {status|publicar|deploy|tudo} [--so nome1,nome2] [--aplicar]"; exit 2 ;;
esac
