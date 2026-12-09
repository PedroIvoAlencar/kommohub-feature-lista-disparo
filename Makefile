.DEFAULT_GOAL := help
SHELL := /bin/bash

MODULE  := github.com/agenciabs7/kommohub
GO      ?= go
COMPOSE ?= docker compose

## help: lista os alvos disponíveis
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //' | awk -F': ' '{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

# ---------------------------------------------------------------- desenvolvimento

## up: sobe o ambiente completo (postgres, redis, api, worker, web, filas, e-mail, stub)
up:
	$(COMPOSE) up --build

## down: derruba o ambiente e remove os volumes
down:
	$(COMPOSE) down -v

## logs: acompanha os logs de todos os serviços
logs:
	$(COMPOSE) logs -f --tail=100

## ps: mostra o estado dos serviços
ps:
	$(COMPOSE) ps

## psql: abre um shell no Postgres do ambiente local
psql:
	$(COMPOSE) exec postgres psql -U kommohub -d kommohub

## redis-cli: abre um shell no Redis do ambiente local
redis-cli:
	$(COMPOSE) exec redis redis-cli

# ---------------------------------------------------------------- go

## build: compila os binários em ./bin
build:
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/api        ./cmd/api
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/worker     ./cmd/worker
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/migrate    ./cmd/migrate
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/migrador   ./cmd/migrador
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/uazapistub ./cmd/uazapistub
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/varredura  ./cmd/varredura
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/integracao-mercadolivre ./cmd/integracao-mercadolivre
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w" -o bin/integracao-olx ./cmd/integracao-olx

## smoke: sobe o banco, roda a api e confere que ela responde e que o RLS vale
smoke:
	@$(COMPOSE) up -d postgres redis
	@until $(COMPOSE) exec -T postgres pg_isready -U kommohub -d kommohub >/dev/null 2>&1; do sleep 1; done
	@$(COMPOSE) run --rm dev-setup >/dev/null
	@$(MAKE) --no-print-directory build
	@DATABASE_URL='postgres://kommohub_app:kommohub_app_dev@127.0.0.1:5432/kommohub?sslmode=disable' \
	 MIGRATIONS_URL='postgres://kommohub:kommohub@127.0.0.1:5432/kommohub?sslmode=disable' \
	 REDIS_ADDR='127.0.0.1:6379' \
	 JWT_SECRET='dev-only-nao-use-em-producao-troque-isto-agora' \
	 MASTER_KEY='ZGV2LW9ubHktMzItYnl0ZS1rZXktbmFvLXVzZSEhISE=' \
	 ./bin/api > /tmp/kommohub-smoke.log 2>&1 & \
	 echo $$! > /tmp/kommohub-smoke.pid; \
	 sleep 4; \
	 echo "healthz: $$(curl -sf localhost:8080/healthz || echo FALHOU)"; \
	 echo "readyz:  $$(curl -sf localhost:8080/readyz  || echo FALHOU)"; \
	 kill $$(cat /tmp/kommohub-smoke.pid) 2>/dev/null; rm -f /tmp/kommohub-smoke.pid
	@echo "RLS (o role da aplicação sem contexto precisa ver 0 linhas):"
	@echo "  messages visíveis: $$($(COMPOSE) run --rm -e PGPASSWORD=kommohub_app_dev --entrypoint psql \
	   dev-setup -h postgres -U kommohub_app -d kommohub -tAc 'SELECT count(*) FROM messages;' 2>/dev/null | tr -d ' \r')"

## test: roda os testes (os de banco precisam de VARREDURA_TEST_DB — ver README)
test:
	$(GO) test ./cmd/... ./internal/... ./api/... -race -count=1

## test-short: pula os testes de banco (só vale depois que eles respeitarem -short)
test-short:
	$(GO) test ./cmd/... ./internal/... ./api/... -short -count=1

## cover: roda a suíte com cobertura e escreve cover.out — o número é um MAPA,
## nunca uma meta: é medido inteiro, com os stubs gerados no denominador, e não
## existe gate. Suíte verde com testes pulados produz um número de ficção — os
## de banco precisam de VARREDURA_TEST_DB.
cover:
	$(GO) test ./cmd/... ./internal/... ./api/... -count=1 -coverprofile=cover.out
	$(GO) tool cover -func=cover.out | tail -1

## cover-html: abre o mapa de linhas descobertas — serve para ESCOLHER o
## próximo teste pelo risco, não para perseguir percentual.
cover-html: cover
	$(GO) tool cover -html=cover.out

## lint: roda o golangci-lint
lint:
	golangci-lint run ./cmd/... ./internal/... ./api/...

## fmt: formata o código Go
fmt:
	$(GO) fmt ./cmd/... ./internal/... ./api/...
	$(GO) vet ./cmd/... ./internal/... ./api/...

## tidy: arruma o go.mod
tidy:
	$(GO) mod tidy

# ---------------------------------------------------------------- geração de código

## gen-stubs: regenera a base NaoImplementado a partir da interface gerada
gen-stubs:
	./scripts/gen-stubs.sh

## gen: regenera o servidor Go e o cliente TypeScript a partir do OpenAPI
gen: gen-go gen-stubs gen-ts gen-sql

## gen-go: gera os tipos e as interfaces do servidor a partir de api/openapi.yaml
gen-go:
	$(GO) run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest \
		-config api/oapi-codegen.yaml api/openapi.yaml

## gen-ts: gera o cliente TypeScript + hooks do TanStack Query
gen-ts:
	cd web && npm run gen

## gen-sql: gera as queries tipadas a partir de migrations + queries
gen-sql:
	$(GO) run github.com/sqlc-dev/sqlc/cmd/sqlc@latest generate

## validate: valida o contrato OpenAPI
validate:
	npx --yes @redocly/cli lint api/openapi.yaml

# ---------------------------------------------------------------- banco

## migrador-status: o que já rodou e o que falta do schema de PRODUÇÃO (DATABASE_URL)
migrador-status:
	$(GO) run ./cmd/migrador status

## migrador-aplicar: aplica as migrations pendentes do schema de PRODUÇÃO (DATABASE_URL)
migrador-aplicar:
	$(GO) run ./cmd/migrador aplicar

## migrate-up: aplica todas as migrations pendentes
migrate-up:
	$(GO) run ./cmd/migrate up

## migrate-down: desfaz a última migration
migrate-down:
	$(GO) run ./cmd/migrate down

## migrate-status: mostra o estado das migrations
migrate-status:
	$(GO) run ./cmd/migrate status

## migrate-new: cria uma migration nova — make migrate-new name=add_algo
migrate-new:
	@test -n "$(name)" || (echo "uso: make migrate-new name=descricao_curta" && exit 1)
	@printf -- '-- +goose Up\n\n-- +goose Down\n' > migrations/$$(date +%Y%m%d%H%M%S)_$(name).sql
	@echo "criada: migrations/$$(date +%Y%m%d%H%M%S)_$(name).sql"

# ---------------------------------------------------------------- produção (verificação)

REGIAO ?= sa-east-1
CLUSTER ?= kommohub-prod
SUBNETS ?= subnet-045dd177f8991826b,subnet-03213fc85b8da4b85
SG_TASKS ?= sg-0cfa744a0ff37c7d7

## prod-api: sobe a API v2 como task descartável dentro da VPC de produção
##           e aponta o painel local para ela. Custa centavos por hora.
prod-api:
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags="-s -w" -o bin/api-amd64 ./cmd/api
	@./scripts/prod-api.sh subir

## prod-api-parar: derruba a task de verificação
prod-api-parar:
	@./scripts/prod-api.sh parar

## prod-schema: reextrai o schema de produção para schema/producao/
prod-schema:
	@./scripts/prod-api.sh schema

# ---------------------------------------------------------------- frontend

## web-dev: sobe só o Vite, apontando para a API local
web-dev:
	cd web && npm run dev

## web-build: gera o bundle de produção do SPA
web-build:
	cd web && npm ci && npm run build

.PHONY: help up down logs ps psql redis-cli build smoke test test-short cover cover-html lint fmt tidy \
        gen gen-go gen-stubs gen-ts gen-sql validate migrador-status migrador-aplicar migrate-up migrate-down migrate-status \
        migrate-new web-dev web-build prod-api prod-api-parar prod-schema
