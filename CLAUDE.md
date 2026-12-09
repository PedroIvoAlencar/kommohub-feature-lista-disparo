# Convenções do KommoHub v2

Contexto do produto e o porquê das escolhas: [PLANO-V2.md](PLANO-V2.md). Onboarding: [README.md](README.md).

## Regras que não se negociam

**`internal/domain` não importa `internal/adapter`.** Toda integração externa entra por interface declarada no domínio. É o que mantém o provedor de WhatsApp trocável.

**O contrato vem primeiro.** Mudou a API? Edite `api/openapi.yaml`, rode `make gen`, e só então implemente. Nunca escreva um handler que o contrato não descreve — o cliente TypeScript é gerado dali, e código escrito à mão dos dois lados foi exatamente o que produziu a maior classe de bugs da v1.

**Mudou o schema de produção? Migration.** Crie `internal/migrador/sql/NNN-nome.sql` (idempotente, sem `BEGIN`/`COMMIT` — o migrador abre a transação), atualize `schema/producao/001_schema_v1.sql` e rode `make gen-sql`. O `TestInstalacaoNovaFicaIgualAProducao` falha se um dos dois faltar. O deploy aplica sozinho, antes de trocar as tasks. Migration aplicada não se edita.

**Todo job é idempotente.** A fila entrega ao menos uma vez. Um redeploy no meio de um processamento roda o job de novo.

**Query com dado de cliente usa `postgres.InTenantTx`.** `InTx` só onde a operação é legitimamente cross-tenant (login, listar contas do usuário, jobs de plataforma).

**Segredo de cliente nunca volta para o navegador.** Só `crypto.Hint()`.

## Escrita

Código, comentários, mensagens de erro e commits em **português**. Identificadores de domínio em português (`TurnoAgente`, `AvancarEpoca`); termos consagrados de infraestrutura ficam como são (`Handler`, `Client`, `Pool`).

Mensagem de erro é texto que um usuário lê: diz o que fazer, não só o que falhou. `"Configure a chave da OpenAI desta conta em Configurações para usar a IA."`, não `"openai key not configured"`.

Comentário explica **por quê**, nunca o quê. O `internal/adapter/redis/client.go` é a referência do tom.

## Antes de abrir PR

```bash
make fmt && make lint && make test && make build
```

No `web/`: `npm run typecheck && npm run lint && npm run test && npm run build`.

## Ao mexer em algo que a v1 já fazia

Confira a §3 do plano. São 31 lacunas numeradas, e várias moram justamente onde o código novo vai passar — referência por nome em vez de id (11), tipo de campo como rótulo em português (13), ação destrutiva sem confirmação (15), filtro no cliente em vez de no servidor (17). Não replique.

Ao corrigir uma delas, cite o número no comentário ou no commit: `corrige lacuna 02 — reordenação de etapas agora persiste`.

## Fase atual

Fase 0 (fundação) concluída. Fase 1 (núcleo: auth, contas, sync do Kommo) é a próxima. Roadmap na §11 do plano.
