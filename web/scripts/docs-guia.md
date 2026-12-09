Esta API deixa um sistema seu — site, formulário, ERP, ferramenta de automação — trabalhar com
uma conta do KommoHub: cadastrar e consultar **leads** e **contatos**, ler as **conversas**,
**mandar mensagens** pelo WhatsApp ou pelo Instagram da conta e **disparar automações**.

## Primeiros passos

1. No painel, um **admin** da conta abre **Configurações › Chaves de API** e cria uma chave.
   Escolha **Operação** para o sistema criar e alterar dados, ou **Leitura** para só consultar.
2. Copie na hora a **chave** (`kh_…`) e o **ID da conta** — a chave não aparece de novo.
3. Faça a primeira chamada:

```bash
curl {{BASE_URL}}/accounts/SEU_ACCOUNT_ID/leads \
  -H "Authorization: Bearer kh_SUA_CHAVE"
```

Para testar por aqui mesmo, cole a chave em **Authentication** e use o botão **Test Request**
de cada operação.

## Como a chave funciona

- **Vale só para a conta em que foi criada.** O `account_id` vai no caminho de toda chamada;
  com outro `account_id`, a resposta é `404`, como se a conta não existisse.
- **Age em nome de quem a criou.** O que ela fizer aparece no painel como feito por essa
  pessoa. Se ela perder o acesso à conta, a chave para de funcionar.
- **Não expira.** Quando um sistema deixar de usá-la, revogue em **Configurações › Chaves de
  API** — a revogação vale na hora.
- **Guarde-a no servidor** do seu sistema, como uma senha. Nunca a coloque no código de uma
  página web ou de um app de celular: quem abre a página vê a chave.
- Cada sistema deve ter **a sua chave**: se uma vazar, você revoga só aquela.

## Respostas e erros

- Tudo é JSON em UTF-8. Datas em RFC 3339, em UTC. Valores em dinheiro vêm em **centavos**.
- Toda resposta de erro tem o mesmo formato:

```json
{ "error": "Frase para mostrar a uma pessoa.", "code": "codigo_estavel", "details": {} }
```

Use o `code` para o seu sistema decidir o que fazer; o `error` é para exibir.

| Status | `code` | Quando |
|---|---|---|
| 401 | `invalid_api_key` | Chave errada, revogada, ou faltando o `Bearer`. |
| 403 | `api_key_read_only` | Chave de **Leitura** tentando criar ou alterar. |
| 403 | `api_key_not_allowed` | Operação que só o painel faz. As liberadas são as desta página. |
| 404 | `not_found` | O recurso não existe — ou é de outra conta. |
| 409 | `lead_ja_existe` e outros | Conflito, como telefone já cadastrado. |
| 422 | `validation_failed` | Algum campo inválido; `details` diz qual. |
| 429 | varia | Muitas chamadas seguidas; espere os segundos do header `Retry-After`. |

## Paginação

As listas recebem `page` (a partir de 1) e `per_page` (até 200) na query e devolvem
`{ "items": [...], "total": 120, "page": 1, "per_page": 25, "has_next": true }`.
Os filtros (`q`, etapa, período) rodam no servidor.

## Receitas

### Cadastrar o lead de um formulário

```bash
curl -X POST {{BASE_URL}}/accounts/SEU_ACCOUNT_ID/leads \
  -H "Authorization: Bearer kh_SUA_CHAVE" \
  -H "Content-Type: application/json" \
  -d '{"name": "Ana Souza", "phone": "(31) 98888-7777", "email": "ana@empresa.com"}'
```

Se o telefone já for de um lead, a resposta é `409` com `code: lead_ja_existe` e o lead
existente em `details.id` — use-o em vez de criar de novo.

### Mandar uma mensagem numa conversa

Ache a conversa (o `q` busca no nome, no telefone e no texto das mensagens) e envie:

```bash
curl "{{BASE_URL}}/accounts/SEU_ACCOUNT_ID/conversations?q=31988887777" \
  -H "Authorization: Bearer kh_SUA_CHAVE"

curl -X POST {{BASE_URL}}/accounts/SEU_ACCOUNT_ID/conversations/ID_DA_CONVERSA/messages \
  -H "Authorization: Bearer kh_SUA_CHAVE" \
  -H "Content-Type: application/json" \
  -d '{"body": "Olá, Ana! Recebemos seu pedido.", "idempotency_key": "pedido-1234", "takeover": false}'
```

A mensagem sai pelo mesmo canal da conversa (WhatsApp ou Instagram). Mande sempre um
`idempotency_key` único por mensagem: se a sua chamada cair e você repetir, ela não sai duas vezes.

**Atenção ao `takeover`.** Por padrão, uma mensagem enviada assume a conversa e a IA para de
responder até alguém devolvê-la no painel — é o comportamento de quando uma pessoa da equipe
entra na conversa. Em avisos automáticos, como este, mande `"takeover": false` para a IA
continuar atendendo.

### Disparar uma automação

Cada automação tem uma URL própria (`webhook_url`, em `GET /accounts/{account_id}/automations`).
Ela não usa a chave — o segredo é a própria URL, então trate-a como uma senha:

```bash
curl -X POST "URL_DA_AUTOMACAO" \
  -H "Content-Type: application/json" \
  -d '{"phone": "+5531988887777", "data": {"origem": "site"}}'
```
