# Ambiente de homologação (branch `homol`)

A homologação é um SEGUNDO recurso Docker Compose no mesmo servidor
(`sp2-gpu-zielhub-1`, Coolify em `painel.zielhub.com`), criado do mesmo
`docker-compose.coolify.yml` — mas da branch **`homol`**, com banco, mídia,
segredos e domínio próprios. Nada é compartilhado com a produção: os volumes
levam o nome do recurso no Coolify, as senhas são geradas de novo, e a mídia
tem o seu domínio via `MIDIA_PUBLICA`.

O fluxo de trabalho: desenvolve-se na `homol`, valida-se em
`kommohub-homol.zielhub.com`, e o que passou vai por merge para a `zielhub`
(a produção do Márcio). A branch `homol` nasceu do topo da `zielhub` e deve
ser realinhada por merge sempre que a produção avançar.

## DNS (Hostinger, zona do zielhub.com) — uma vez

| Nome | Tipo | Valor |
|---|---|---|
| `kommohub-homol` | A | 177.104.146.202 |
| `kommohub.midia-homol` | A | 177.104.146.202 |

## Criar o recurso no Coolify — uma vez

1. No projeto **KommoHub**, criar um ambiente `homol` (ou um projeto novo) e,
   dentro dele, um recurso *Docker Compose* do repositório `Web34dev/kommohub`:
   - **Branch: `homol`**
   - Base directory: `/`
   - Docker Compose location: `/docker-compose.coolify.yml`
   - *Auto Deploy* ligado: push na `homol` implanta sozinho.
2. **Domínios** (campo *Domains* de cada serviço):
   - `web`: `https://kommohub-homol.zielhub.com`
   - `api`: `https://kommohub-homol.zielhub.com/api`
   - `garage`: `https://kommohub.midia-homol.zielhub.com:3900`
   - `integracao-mercadolivre`: `https://kommohub-homol.zielhub.com/integracao-mercadolivre:8080`
     (só a 8080; a 8081 é interna)
   - `integracao-olx`: `https://kommohub-homol.zielhub.com/integracao-olx:8080` (idem)
   - Ao salvar um domínio, o Coolify cria sozinho a variante `www.`, sem DNS:
     apague-a.
3. **Variáveis** (*Environment Variables*; segredos com *Build time: Not
   available during build*, como na produção):
   - `PUBLIC_API_URL=https://kommohub-homol.zielhub.com/api`
   - `CORS_ORIGINS=https://kommohub-homol.zielhub.com`
   - `MIDIA_PUBLICA=midia-homol.zielhub.com`
   - `URL_PUBLICA_MERCADOLIVRE=https://kommohub-homol.zielhub.com/integracao-mercadolivre`
     e `URL_PAINEL=https://kommohub-homol.zielhub.com`: é delas que saem a URL
     de retorno e a de notificações que o app do Mercado Livre de TESTE recebe.
     O app de homologação é outro, não o de produção — um app tem uma URL de
     notificação só (docs/integracoes.md).
   - `URL_PUBLICA_OLX=https://kommohub-homol.zielhub.com/integracao-olx`: sem
     ela, a URL de retorno e as dos webhooks da OLX apontariam para a produção.
   - `INTEGRACOES=mercadolivre=http://integracao-mercadolivre:8081,olx=http://integracao-olx:8081`:
     a OLX só aparece no painel com ela (na produção fica de fora até o chat e
     os leads dela estarem prontos).
   - `JWT_SECRET`, `MASTER_KEY`: **novos** (`openssl rand -base64 32`), nunca
     os da produção — sessão de homol não pode valer lá.
   - `SECRETS_KEY_V1`: **nova e verdadeira** (64 hex: `openssl rand -hex 32`).
     Diferente do ensaio da migração, aqui o banco nasce VAZIO: as credenciais
     (uazapi/Kommo/OpenAI de teste) são cadastradas no próprio ambiente e
     precisam ser decifráveis.
   - As `SERVICE_PASSWORD_*`/`SERVICE_HEX_64_*` o Coolify gera sozinho para o
     recurso novo — senha de banco e chaves de Garage próprias, sem ação.
4. **Deploy.** No PRIMEIRO deploy, com `MIGRADOR_CRIAR_BASE=1`, o `migrador`
   carrega a base da v1 num banco virgem (`docs/schema-producao-v1.sql`,
   embutida no binário) e só então aplica as migrations; a `api` sobe depois
   dele. Depois de subir, apague a variável: banco vazio num deploy seguinte é
   volume perdido, e o certo é o migrador parar.

## Primeiro acesso

O banco nasce vazio e não há super admin. Dois caminhos:

- **Cadastro público**: `https://kommohub-homol.zielhub.com/cadastro` cria
  org + conta + usuário — é o caminho normal para quem vai testar.
- **Super admin**, quando precisar (gestão de acessos): no terminal do
  servidor, pelo Postgres do recurso homol — identifique o contêiner com
  `docker ps | grep homol` antes, para NUNCA confundir com o da produção.

## O que a homologação NÃO faz

- **Não fala com os clientes reais.** Cadastre credenciais de TESTE (instância
  de uazapi de teste, conta Kommo de sandbox). O webhook do uazapi registrado
  por um número adicionado aqui aponta para `…homol…/api` — jamais adote aqui
  uma instância que a produção usa: o registro de webhook é um por instância,
  e adotá-la REPONTA as mensagens do cliente para a homologação.
- **Não compartilha banco nem mídia com a produção** — restaurar um dump de
  produção aqui exige trocar `SECRETS_KEY_V1` pela real (e aí as credenciais
  reais ficam vivas: só com os webhooks/relógio conscientes disso).

## Dia a dia

- Push na `homol` → deploy automático. Migration nova roda pelo `migrador`
  antes de a `api` subir, como na produção.
- Logs, consulta SQL e varredura avulsa: igual ao README, trocando o grep do
  contêiner pelo recurso homol.
- O `relogio` fica **ligado** (tick/automações funcionam no teste); o backup
  diário escreve no volume do próprio recurso.
