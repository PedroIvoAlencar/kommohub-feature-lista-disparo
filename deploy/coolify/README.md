# KommoHub no servidor próprio (Coolify)

Esta é a instalação da zielhub fora da AWS. Roda no servidor `sp2-gpu-zielhub-1` (177.104.146.202), gerenciado pelo Coolify em `painel.zielhub.com`. O endereço continua `kommohub.zielhub.com`.

Está em produção aqui desde 03/10/2026. A instalação da zielhub não depende mais da AWS: banco, mídia, agendamentos e backup moram neste servidor. As outras instalações (dakza, agenciabs7) continuam na AWS, em `deploy/economico`.

O servidor também roda outras aplicações (`plataforma-ia`, `zielhub-site`). Por isso o KommoHub fica num recurso só, com rede, volumes e limites próprios, e nada dele abre porta no host.

## O que roda

Definido em [`docker-compose.coolify.yml`](../../docker-compose.coolify.yml), na raiz do repositório.

| Serviço | O que é | Limite |
|---|---|---|
| `postgres` | PostgreSQL 18, o banco (schema de produção v1) | 1 vCPU, 1,5 GB |
| `garage` | Garage 2.3, o S3 da mídia (bucket `kommohub`) | 0,5 vCPU, 512 MB |
| `migrador` | aplica as migrations de `internal/migrador/sql` e sai; a `api` só sobe depois | — |
| `api` | o backend, **uma réplica só**: sem Redis, o tempo real vive no processo | 1 vCPU, 1 GB |
| `web` | nginx com o painel e a landing (`/lp`) | 0,25 vCPU, 128 MB |
| `relogio` | supercronic: `tick` a cada 5 min, `varredura -novos 25m -gravar` a cada 20 e o backup diário | 0,5 vCPU, 512 MB |
| `integracao-mercadolivre` | a integração com o Mercado Livre ([docs/integracoes.md](../../docs/integracoes.md)): recebe as notificações, guarda os tokens dos vendedores no schema `integracao_mercadolivre` e conversa com a `api` pela rede interna | 0,25 vCPU, 192 MB |
| `integracao-olx` | a integração com a OLX ([docs/plano-integracao-olx.md](../../docs/plano-integracao-olx.md)): recebe os webhooks do chat, dos leads e do status dos anúncios, guarda os tokens no schema `integracao_olx` e conversa com a `api` pela rede interna | 0,25 vCPU, 128 MB |

As imagens saem de [`Dockerfile`](Dockerfile) (alvos `api`, `migrador`, `relogio`, `integracao-mercadolivre` e `integracao-olx`) e de [`Dockerfile.web`](Dockerfile.web). O contexto dos dois é a raiz do repositório.

## Criar o recurso no Coolify

1. **Projeto:** criar o projeto "KommoHub". Dentro dele, um recurso do tipo *Docker Compose* a partir do repositório `Web34dev/kommohub`, branch `zielhub`. A autorização é por GitHub App ou deploy key.
   - Base directory: `/`
   - Docker Compose location: `/docker-compose.coolify.yml`
2. **Domínios**, no campo *Domains* de cada serviço:
   - `web`: `https://kommohub.zielhub.com`
   - `api`: `https://kommohub.zielhub.com/api`. A api aceita o caminho com ou sem o `/api`.
   - `garage`: `https://kommohub.midia.zielhub.com:3900`. A porta indica para onde o Traefik encaminha; o endereço público segue na 443.
   - `integracao-mercadolivre`: `https://kommohub.zielhub.com/integracao-mercadolivre:8080`. **Só a 8080.** A 8081 é a porta do núcleo e não pode ganhar domínio. O serviço aceita o caminho com ou sem o prefixo.
   - `integracao-olx`: `https://kommohub.zielhub.com/integracao-olx:8080`, com a mesma regra: só a 8080. Só quando a OLX entrar em `INTEGRACOES`.
   - Ao salvar um domínio, o Coolify cria sozinho a variante `www.`, sem DNS: apague-a.
3. **Variáveis**, em *Environment Variables*, marcadas como segredo:
   - `JWT_SECRET`, `MASTER_KEY` e `SECRETS_KEY_V1`. São **as mesmas da AWS**, copiadas idênticas dos parâmetros SSM `/kommohub/jwt`, `/kommohub/master` e `/kommohub/secretsv1`.
     - Trocar `SECRETS_KEY_V1` torna ilegíveis as credenciais de todos os clientes.
     - Trocar `JWT_SECRET` desloga todo mundo.
   - O Coolify gera sozinho a senha do Postgres e as chaves do Garage (`SERVICE_PASSWORD_*` e `SERVICE_HEX_64_*`).
   - Também gera os dois segredos da integração com o Mercado Livre:
     - `SERVICE_PASSWORD_64_INTEGRACAOML` assina a conversa entre a `api` e o serviço.
     - `SERVICE_HEX_64_INTEGRACAOMLCHAVE` sela os tokens dos vendedores. Trocar essa chave obriga todas as contas a reconectar o Mercado Livre.
   - E os dois da OLX, com o mesmo papel: `SERVICE_PASSWORD_64_INTEGRACAOOLX` e `SERVICE_HEX_64_INTEGRACAOOLXCHAVE`.
   - Fora de produção, `URL_PUBLICA_MERCADOLIVRE`, `URL_PUBLICA_OLX` e `URL_PAINEL` apontam os serviços para o domínio do ambiente.
   - `OLX_IPS_PERMITIDOS` (opcional, separado por vírgula) restringe de onde os webhooks da OLX podem vir; a OLX publica o `54.162.151.93`. Vazio, vale só o segredo da URL de cada conexão.
   - `INTEGRACOES` (opcional): as integrações que o painel oferece. Vazia, só o Mercado Livre; a OLX entra com `INTEGRACOES=mercadolivre=http://integracao-mercadolivre:8081,olx=http://integracao-olx:8081`, quando o chat e os leads dela estiverem prontos.
   - `HERMES_BASE_URL`, `HERMES_CHAVE_ADMIN`, `HERMES_API_KEY` e `HERMES_MODELO_RAPIDO` (opcionais): o Hermes, os modelos da ZielHub no LiteLLM (`https://ia.zielhub.com/v1`). `HERMES_CHAVE_ADMIN` é a master key do LiteLLM (a `LITELLM_MASTER_KEY` do recurso `plataforma-ia`): com ela, cada conta que liga o Hermes ganha uma chave virtual só dela, gerada pelo KommoHub. `HERMES_API_KEY` é a reserva, uma chave virtual do KommoHub, para quando a geração falha. As duas são coladas pelo usuário, com **Build time: Not available during build**. Sem `HERMES_BASE_URL`, o card do Hermes não aparece.
   - `MIGRADOR_CRIAR_BASE=1` só no primeiro deploy de uma instalação nova (banco vazio). Fora disso, fica sem valor: banco vazio é volume perdido, e o migrador para.
   - Todo segredo fica com **Build time: Not available during build**. Por padrão o Coolify passa cada variável ao build como argumento, e o valor aparece no log do deploy. Nenhuma imagem precisa de variável no build.
4. **DNS na Hostinger** (zona do `zielhub.com`):
   - registro A `kommohub.midia` → 177.104.146.202;
   - na virada, o `kommohub` passa de CNAME do ALB para A → 177.104.146.202.

### Ajuste no proxy (uma vez)

O Traefik do Coolify lê o corpo de um pedido por no máximo 60 s. O envio de anexos pelo painel (3 × 16 MB) precisa de até 5 min em conexão lenta, e a API já espera esse tempo (`PrazoDeUpload`).

Em *Servers › localhost › Proxy › Configuration*, acrescentar ao `command`:

```
- '--entrypoints.http.transport.respondingTimeouts.readTimeout=300s'
- '--entrypoints.https.transport.respondingTimeouts.readTimeout=300s'
```

Ao salvar, o proxy reinicia e todas as aplicações do servidor ficam fora por alguns segundos. Faça isso numa janela.

## Migração da AWS

Feita para a zielhub em 03/10/2026, com uns 5 minutos fora do ar. O roteiro fica aqui para a próxima instalação que sair da AWS. O que se aprendeu na prática:

- **Os 3 segredos só são colados por quem tem acesso ao SSM**, um por vez, direto do terminal para a área de transferência: `aws ssm get-parameter --name /kommohub/jwt --with-decryption --query Parameter.Value --output text | tr -d '\n' | pbcopy`. Antes de congelar a AWS, confira que o Coolify ficou idêntico ao SSM comparando o SHA-256 dos dois lados, nunca o valor.
- **O Coolify não apaga variável que o compose referencia.** As `ORIGEM_*` saem esvaziando o valor.
- **Para testar uma URL assinada, use GET e não HEAD**: o método entra na assinatura, e `curl -I` devolve 403 mesmo com o link certo.
- **Os arquivos em `/tmp` dos contêineres somem a cada deploy.** Confira se a consulta de comparação ainda existe antes de confiar num "idêntico".

### Ensaio (de dia, sem tocar a produção)

1. DNS: registro A `kommohub-ensaio` → 177.104.146.202. Os domínios do `web` e da `api` ficam provisoriamente em `https://kommohub-ensaio.zielhub.com` e `…/api`.
2. Variáveis do ensaio:
   - `PUBLIC_API_URL=https://kommohub-ensaio.zielhub.com/api`
   - `CORS_ORIGINS=https://kommohub-ensaio.zielhub.com`
   - `RELOGIO=desligado`
   - `SECRETS_KEY_V1` **de mentira** (64 hex quaisquer). Assim as credenciais dos clientes ficam ilegíveis, e nada do ensaio consegue falar com uazapi, Kommo ou OpenAI de verdade, nem mandar a fila de envios aos leads.
3. O primeiro deploy sobe `postgres` e `garage`. O `migrador` falha porque o banco está vazio (sem `MIGRADOR_CRIAR_BASE=1`, ele se recusa a criar a base), então a `api` não sobe. É esperado: segue a importação.
4. Importe o banco e a mídia (seção seguinte) e faça deploy de novo.
5. Confira:
   - login;
   - conversas, ficha e Leads;
   - foto, áudio e documento abrindo pelo endereço `kommohub.midia.zielhub.com`, com o documento baixando com o nome original;
   - envio de anexo grande;
   - `migrador status` com todas aplicadas e nenhuma pendente;
   - `docker stats` dentro dos limites.

### Importar banco e mídia

As credenciais de origem entram como variáveis do recurso no Coolify, coladas por quem tem acesso à AWS, e saem depois da virada. Os comandos rodam no terminal do servidor (*Servers › localhost › Terminal*) e não contêm segredo.

- **Banco.** A variável `ORIGEM_DATABASE_URL` é a URL do RDS, lida de `/kommohub/db/url`. O RDS precisa estar aberto para 177.104.146.202 durante a cópia.

  ```sh
  PG=$(docker ps --format '{{.Names}}' | grep '^postgres-' | head -1)
  docker exec "$PG" sh -c 'pg_dump --format=custom --no-owner --no-acl "$ORIGEM_DATABASE_URL" \
    | pg_restore --clean --if-exists --no-owner --no-acl -U kommohub -d kommohub'
  docker exec "$PG" psql -U kommohub -d kommohub -c 'select count(*) as conversas from conversations' \
    -c 'select count(*) as mensagens from messages' -c 'select count(*) as contas from accounts'
  ```

  Rode as mesmas contagens na origem para comparar:

  ```sh
  docker exec "$PG" sh -c 'psql "$ORIGEM_DATABASE_URL" -c "select count(*) from conversations"'
  ```

- **Mídia.** Variável `ORIGEM_BUCKET=kommohub-midia-667558012838`. O bucket de origem libera leitura **só para o IP do servidor**, por uma política temporária do bucket na AWS, e a cópia é anônima: ninguém digita chave da AWS. Rodar de novo copia só o que mudou.

  ```sh
  aws s3api put-bucket-policy --bucket kommohub-midia-667558012838 --policy '{"Version":"2012-10-17","Statement":[{"Sid":"MigracaoCoolifyLeitura","Effect":"Allow","Principal":"*","Action":["s3:GetObject","s3:ListBucket"],"Resource":["arn:aws:s3:::kommohub-midia-667558012838","arn:aws:s3:::kommohub-midia-667558012838/*"],"Condition":{"IpAddress":{"aws:SourceIp":"177.104.146.202/32"}}}]}'
  ```

  Como a condição fixa um IP, a AWS não considera a política pública e o bloqueio de acesso público do bucket continua ligado. Depois da cópia: `aws s3api delete-bucket-policy --bucket kommohub-midia-667558012838`. Com `ORIGEM_AWS_ACCESS_KEY_ID` e `ORIGEM_AWS_SECRET_ACCESS_KEY` definidas, a cópia usa a chave em vez do IP.

  ```sh
  docker exec "$(docker ps --format '{{.Names}}' | grep '^relogio-' | head -1)" importar-midia
  ```

### Virada (janela de ~30 min, à noite)

1. Ajuste do proxy, se ainda não foi feito.
2. **Congelar a AWS**, para que nada mais escreva no RDS:

   ```sh
   aws ecs update-service --cluster kommohub --service kommohub-api --desired-count 0
   aws ecs update-service --cluster kommohub --service kommohub-web --desired-count 0
   aws events disable-rule --name kommohub-tick
   aws events disable-rule --name kommohub-varredura-novos
   ```

3. **Abrir o RDS só para o servidor:**
   - `aws rds modify-db-instance --db-instance-identifier kommohub --publicly-accessible --apply-immediately`
   - regra de entrada 5432 de `177.104.146.202/32` no security group `kh-db`.
4. **Importar o banco e a mídia** de novo: a importação substitui o que o ensaio deixou.
5. **Trocar as variáveis** para as definitivas:
   - `PUBLIC_API_URL=https://kommohub.zielhub.com/api`
   - `CORS_ORIGINS=https://kommohub.zielhub.com`
   - `SECRETS_KEY_V1` verdadeira
   - `RELOGIO=ligado`

   Domínios em `kommohub.zielhub.com`. Deploy.
6. **DNS:** `kommohub` passa a A → 177.104.146.202 (TTL 300). O Traefik emite o certificado em seguida.
7. **Fechar o RDS:** `--no-publicly-accessible` e remover a regra do `kh-db`. Remover a política temporária do bucket (`delete-bucket-policy`) e apagar as variáveis `ORIGEM_*` do Coolify.

### Conferência depois da virada

1. **Endereço e banco:**
   - `dig kommohub.zielhub.com @8.8.8.8` → 177.104.146.202;
   - `curl https://kommohub.zielhub.com/api/readyz` → 200 (confere o Postgres).
2. **Painel:** login, conversas e mídia antiga abrindo.
3. **WhatsApp:**
   - mensagem de um celular de teste chega na thread e a IA responde;
   - anexo enviado pelo painel chega no celular (o uazapi baixou do Garage).
4. **Instagram:** a DM chega.
5. **Kommo:** mover um card gera `status_lead` no log da `api`.
6. **Relógio:** log do `relogio` com o `tick` de 5 em 5 min.

### Voltar para a AWS

- **Antes de trocar o DNS:** religar os serviços ECS (`--desired-count 1`) e as duas regras do EventBridge.
- **Depois de trocar o DNS:** o banco novo já recebeu escrita. Voltar exige devolver um dump dele ao RDS antes de religar.

A AWS fica parada (ECS em 0, regras desligadas, RDS com snapshot manual) por 15 dias, e só então o kommohub é removido de lá. Hermes e guru-ia não são tocados.

## Homologação

O ambiente de desenvolvimento/homologação é um segundo recurso Compose no
mesmo servidor, da branch `homol`, com banco, mídia e segredos próprios.
Roteiro completo em [`HOMOL.md`](HOMOL.md).

## Dia a dia

- **Deploy:** push na branch `zielhub` e *Deploy* no Coolify. O `migrador` roda antes da `api` a cada deploy. Migration nova segue a regra de sempre (CLAUDE.md).
- **Logs:** pelo Coolify (*Logs* de cada serviço) ou `docker logs`. A `api` registra cada requisição como `"msg":"request"`, com método, caminho e status. O antigo filtro do CloudWatch vira busca nesse log (`"agente não respondeu"`, `"uso de IA"`, `"/webhooks/"`).
- **Consulta SQL** (era o `consulta.sh` via Fargate), no terminal do servidor:

  ```sh
  PG=$(docker ps --format '{{.Names}}' | grep '^postgres-' | head -1)
  docker exec "$PG" psql -U kommohub -d kommohub -c 'select name from accounts'
  ```

- **Varredura avulsa:** `docker exec <relogio-…> varredura <flags>`. O contêiner tem o ambiente completo.
- **API para sistemas de fora:** a documentação pública fica em `https://kommohub.zielhub.com/docs`, gerada do contrato no build do `web`. As chaves (`kh_…`) são criadas pelo admin da conta em *Configurações › Chaves de API*. A chave só funciona nas operações que o `api/openapi.yaml` marca com `apiKeyAuth`; marcar uma operação libera a chave nela e a põe na `/docs`.

### Backup

O `relogio` faz o backup todo dia às 03:00 de Brasília, no volume `kommohub-backups`:

- `backup-banco`: `pg_dump` em `/backups/banco`, guardando 14 dias (`BACKUP_DIAS`);
- `backup-midia`: cópia incremental do Garage em `/backups/midia`, que nunca apaga o que saiu do Garage.

O backup fica **no mesmo servidor**. Protege de exclusão por engano e de dado corrompido, não de perder o disco. Para guardar fora, copie a pasta do volume (`docker volume inspect` mostra o caminho no host) ou aponte um destino S3 em *Backups* no Coolify.

Rodar na hora e conferir:

```sh
R=$(docker ps --format '{{.Names}}' | grep '^relogio-' | head -1)
docker exec "$R" backup-banco
docker exec "$R" ls -lh /backups/banco
```

Restaurar um dump, o que **substitui o banco inteiro**:

```sh
R=$(docker ps --format '{{.Names}}' | grep '^relogio-' | head -1)
PG=$(docker ps --format '{{.Names}}' | grep '^postgres-' | head -1)
docker cp "$R":/backups/banco/kommohub-AAAA-MM-DDTHHMM.dump /tmp/restaurar.dump
docker cp /tmp/restaurar.dump "$PG":/tmp/restaurar.dump
docker exec "$PG" pg_restore --clean --if-exists --no-owner --no-acl -U kommohub -d kommohub /tmp/restaurar.dump
```

Pare a `api`, o `relogio` e os serviços de integração (`integracao-mercadolivre`, `integracao-olx`) antes de restaurar, e faça deploy depois. Os serviços guardam os tokens dos vendedores no mesmo banco.

## Diferenças em relação à AWS

- **Varredura de mídia órfã:** o Garage não implementa tags de objeto. Por isso `varredura -midia-orfa -gravar` falha ao marcar, e a expiração de 90 dias da mídia órfã (regra de ciclo de vida do bucket na AWS) não existe aqui. A varredura de duplicatas, a agendada, não usa nada disso.
- **Chaves de acesso:** as chaves do S3 são as do Garage (`AWS_*` no compose). Na AWS vinham do papel da task.
