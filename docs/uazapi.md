# Integração com o uazapi (WhatsApp)

Estudo para reimplementar a integração de WhatsApp na v2. Junta três fontes:

1. **A API pública do uazapi** — verificada contra o spec OpenAPI autoritativo
   `https://docs.uazapi.com/openapi-bundled.json` (OpenAPI 3.1.0, "uazapiGO —
   WhatsApp API" v2.1.1, 132 paths), inspecionado campo a campo no JSON.
2. **Os dados reais de produção** — extraídos por tasks descartáveis somente
   leitura dentro da VPC. Nenhum segredo em claro saiu da máquina.
3. **A porta `WhatsAppProvider`** já desenhada em
   `internal/domain/conversation/whatsapp.go`, à qual tudo é mapeado.

---

## 1. Como o v1 usa o uazapi (confirmado nos dados)

Isto é o que a produção realmente faz — a base sobre a qual a v2 replica.

**Um servidor, hospedado.** As 14 contas usam o mesmo host:
`https://ymtenergiasolar.uazapi.com` — um subdomínio dedicado no SaaS do
`uazapi.com`. Não é self-hosted. A URL base por instalação é
`https://<subdominio>.uazapi.com`.

**Dois tokens, o modelo padrão do uazapi:**

| Credencial (tabela `credentials`) | Formato real | Papel |
|---|---|---|
| `uazapi_url` | `https://ymtenergiasolar.uazapi.com` | o servidor |
| `uazapi_token` | 50 caracteres | **admin token** — cria e gerencia instâncias |
| `uazapi_instance` | UUID de 36 caracteres | **token da instância** — envia e opera aquela conta |

Os três estão cifrados em `credentials.secret_ref` (AES-256-GCM, chave hex,
nonce de 12 bytes) e são lidos com `crypto.AbridorV1` — o mesmo esquema do token
do Kommo. Ver `docs/decisoes.md` §12.

**`whatsapp_instances` é um espelho fino.** Colunas: `name` (genérico,
`acct-instance`), `status` (`connected`/`disconnected`/`waiting`), `phone`. O
`token_ref` está **vazio** — o token real mora em `credentials`, não aqui.

**O ingest NÃO passa por `webhook_events`.** Descoberta que muda a
implementação: não há um único evento `source='uazapi'` em `webhook_events`
(a tabela só tem kommo/noreply/hook, os dois últimos vazios). O worker de
ingestão do v1 recebe o webhook e escreve a mensagem **direto na tabela
`messages`**. A v2 pode manter isso: webhook → dedupe → `messages`.

**As mensagens são Baileys por baixo.** Os `external_id` das 27.562 mensagens
são IDs nativos do WhatsApp (`3AB61C0073E4CD110592`, `AC29631779FFFE...`), a
assinatura das libs multi-device tipo Baileys. Tipos que o pipeline trata, nas
duas direções: `text`, `image`, `audio`, `video`, `document`, `sticker`.

---

## 2. Autenticação

Dois esquemas `apiKey`, ambos em **header**:

- **`token`** — token da instância. É a segurança **global** do documento, então
  toda operação do dia a dia (conectar, status, enviar, webhook por instância,
  baixar mídia) exige este header.
- **`admintoken`** — token do servidor. Exigido pelos endpoints de plataforma
  (criar/listar instâncias, webhook global, restart, rotação).

O `token` de cada instância **nasce no corpo da resposta de
`POST /instance/create`** e não é recuperável depois pela API — tem que ser
persistido no momento da criação. (No nosso caso ele já existe em
`credentials.uazapi_instance`, então a criação já aconteceu no v1.)

---

## 3. Ciclo de vida da instância

```
1. POST /instance/create            (admintoken)
   └─> 200: { instance, token, connected, loggedIn, name, info }
       ▲ GUARDE o `token` — autentica todo o resto. Estado inicial: disconnected.

2. POST /instance/connect           (token da instância)
   ├─ body sem `phone`  ──> gera QR code            (timeout ~2 min)
   └─ body com `phone`  ──> gera código de pareamento (paircode, ~5 min)
   200: { connected, loggedIn, jid, instance }; estado -> "connecting".
   Pode retornar 429 (limite de conexões do servidor) ou 503 — tratar com backoff.

3. GET /instance/status             (token) — POLLING durante o pareamento
   200: { instance, status }   status ∈ disconnected|connecting|connected|hibernated
   Enquanto "connecting", devolve o QR/paircode ATUALIZADO (renova sozinho).
   Repetir até status = "connected".

Encerramento / manutenção:
   POST /instance/disconnect         (token)  logout; exige novo QR para voltar
   POST /instance/reset              (token)  reinicia o runtime sem apagar o registro
   DELETE /instance                  (token)  remove a instância (destrutivo)
   POST /instance/updateInstanceName (token)  renomeia
```

Plataforma (admintoken): `GET /instance/all` (lista tudo — bom para o job de
reconciliação de status), `POST /admin/restart` (reinicia a app; todas as
instâncias reconectam), `POST /admin/token/rotate` (**1 rotação / 24 h**).

---

## 4. Envio de mensagens

Todos usam header `token` e devolvem o objeto da mensagem. Campos comuns:
`delay` (ms antes de enviar), `readchat`/`readmessages`, `replyid`, `mentions`,
`track_source`/`track_id` (correlação), `async` (enfileira e responde na hora).

### Texto — `POST /send/text`
```jsonc
// headers: { "token": "<instancia>", "Content-Type": "application/json" }
{ "number": "5511999999999", "text": "Olá!",   // obrigatórios
  "linkPreview": true, "replyid": "", "delay": 0, "track_id": "" }
```

### Mídia — `POST /send/media`
```jsonc
{ "number": "5511999999999",
  "type": "image",              // image|video|videoplay|document|audio|myaudio|ptt|ptv|sticker
  "file": "https://... ou base64",  // obrigatórios: number, type, file
  "text": "legenda", "docName": "arquivo.pdf", "mimetype": "image/jpeg" }
```
`ptt` = áudio de voz · `myaudio` = áudio como arquivo · `ptv` = nota de vídeo ·
`videoplay` = vídeo autoplay/gif.

Outros no spec: `/send/menu` (botão/lista/enquete), `/send/carousel`,
`/send/contact`, `/send/location`, `/send/status`, `/send/pix-button`,
`/message/presence` ("digitando"/"gravando").

---

## 5. Webhooks (recebimento)

### Registrar — `POST /webhook` (header `token`)
```jsonc
{ "url": "https://api.nossa/webhooks/whatsapp/<account_id>",  // obrigatório
  "events": ["messages", "messages_update", "connection"],
  "excludeMessages": ["wasSentByApi"],   // evita o loop de eco das próprias mensagens
  "enabled": true }
```
- `GET /webhook` → **array** (sempre, mesmo com um só). Cada item tem `id`.
- **Uma instância aceita VÁRIOS webhooks** (produção tem contas com 2–3, até
  duplicados). Sem `action`/`id` no POST é o **modo simples**: upsert de "um"
  webhook gerenciado — ambíguo quando já existem vários. O **modo avançado**
  usa `action`: `add` cria (id gerado), `update` + `id` **substitui o registro
  inteiro** (reenviar todos os campos ao mudar um), `delete` + `id` remove.
  O corte v1→v2 usa add + update(enabled=false) — desativar é reversível.
- Webhook global (admintoken): `POST /globalwebhook`.
- Sem URL pública: `GET /sse` (Server-Sent Events, auth por query param `token`
  — **cuidado: o token vaza em log de proxy; não logar a URL**).

### Tipos de evento (enum exato)
`connection`, `history`, `messages`, `messages_update`, `newsletter_messages`,
`call`, `contacts`, `presence`, `groups`, `labels`, `chats`, `chat_labels`,
`blocks`, `sender`.

Os que importam para atendimento:

| Evento | Quando | Uso na v2 |
|---|---|---|
| `messages` | Nova mensagem (recebida ou enviada, se não filtrada) | ingestão → `messages` → turno de IA |
| `messages_update` | Status de entrega (Sent→Delivered→Read) ou edição | atualizar `delivery_status` |
| `connection` | Estado do número; inclui QR/paircode renovado | atualizar `whatsapp_status`, alimentar a tela de QR |

### Formato do payload de mensagem (schema `Message`)

Envelope entregue: `{ EventType, token, ...dados no schema Message }`.
Campos confirmados: `id`, `messageid`, `chatid`, `sender`, `senderName`,
`isGroup`, `fromMe`, `wasSentByApi`, `messageType`, `source`, `text`,
`messageTimestamp` (integer, **em milissegundos**), `status`, `quoted`, `edited`,
`reaction`, `content` (JSON bruto do WhatsApp), `fileURL`, `owner`, `sender_pn`.

> **Não existe `pushName`** no spec — o equivalente é **`senderName`**. O stub de
> desenvolvimento (`cmd/uazapistub`) hoje emite `pushName`; alinhar ao real.

Distinguir lead × próprio número:
- `fromMe = false` → mensagem do **lead** (é a que dispara o turno de IA)
- `fromMe = true` → enviada pelo próprio número
- `wasSentByApi = true` → originada pela **nossa** API — filtrar para não ecoar

Mídia: `messageType` indica o tipo (`imageMessage`, `audioMessage`…) e o binário
vem por `POST /message/download` usando o `id`.

---

## 6. Mapeamento para a porta `WhatsAppProvider`

| Método do domínio | Endpoint / evento | Notas |
|---|---|---|
| `Conectar` | `POST /instance/connect` + polling em `GET /instance/status` | `create` já ocorreu no v1 (token em `credentials`). Sem `phone` → QR; o QR renovado sai do `status`. |
| `Status` | `GET /instance/status` | `{instance, status}`, status ∈ disconnected/connecting/connected/hibernated |
| `EnviarTexto` | `POST /send/text` | **idempotência é do nosso lado** — o spec não tem chave server-side. Dedupe por `external_id` no Redis (§4.2 do plano); `track_id` só correlaciona. |
| `BaixarMidia` | `POST /message/download` (`id`) | opções: `return_link`, `generate_mp3` (MP3/OGG), `transcribe`+`openai_apikey` |
| `RegistrarWebhook` | `POST /webhook` (`url`, `excludeMessages:["wasSentByApi"]`) | um por instância |
| `InterpretarWebhook` | evento `messages` → schema `Message` sob `{EventType, token}` | discriminar por `EventType`; `senderName` (não `pushName`); timestamp em **ms**; filtrar `wasSentByApi` |

O modelo real bate com o que a porta já prevê: `Credenciais{URLServidor,
AdminToken, InstanceToken}` = `uazapi_url` + `uazapi_token` + `uazapi_instance`.
`Capacidades{PareiaPorQR:true, Oficial:false}`.

---

## 7. Riscos e cuidados

- **Banimento** — número não oficial, sujeito a bloqueio do WhatsApp. Respeitar
  `delay` entre envios, horário comercial e opt-out; rate limit de envio por
  número (a porta já reserva `ratelimit.WhatsAppPorNumia`). É o argumento da
  decisão 7 (caminho para a API oficial da Meta).
- **429/503 no `connect`** — limite de instâncias conectadas do servidor. Backoff
  no fluxo de conexão, não no `status`.
- **Loop de eco** — sempre registrar o webhook com `excludeMessages:
  ["wasSentByApi"]`, senão a IA reprocessa as próprias respostas.
- **Token na criação** — o `token` da instância só aparece uma vez; perdê-lo
  exige recriar. No nosso caso já está em `credentials`.
- **`/webhook/errors` é volátil** (últimos 20, em memória) — logar as falhas de
  entrega do nosso lado.
- **Ações destrutivas** — `DELETE /instance` e `POST /admin/restart` exigem
  confirmação explícita na UI (lacuna 15).

---

## 8. O que confirmar contra tráfego real antes de fixar o parser

Nenhum endpoint é duvidoso — todos existem no spec. As incertezas são de
**forma de payload**, e a forma de resolvê-las é capturar um webhook real:

1. **Aninhamento do payload `messages`.** Confirmado que o envelope traz
   `EventType` e `token` no topo com os dados no schema `Message`; **se os campos
   vêm sob uma chave (`message`/`data`) ou achatados não está confirmado.**
   Capturar um webhook real e fixar o parser sobre ele.
2. **Contradição na doc** — o spec também define um `WebhookEvent = {event,
   instance, data}` idealizado, com valores que não batem com o enum de
   assinatura nem com `EventType`. A fonte de verdade é `EventType`; ignorar o
   schema idealizado.
3. **Idempotência de envio** — garantida pela nossa camada (dedupe por
   `external_id` no Redis), não pelo uazapi.

**Como capturar o tráfego real com baixo risco:** registrar temporariamente um
webhook de uma instância de teste apontando para um coletor, ou ler as
`messages` já existentes (o `content` guarda o JSON bruto do WhatsApp, que revela
a forma). A segunda opção não toca em nada em produção.

---

## 9. Próximos passos de implementação (fase 2 do plano)

1. **Adapter `internal/adapter/whatsapp/uazapi`** implementando
   `WhatsAppProvider`, lendo `Credenciais` do `credencial.Servico` (que já
   decifra `uazapi_*`).
2. **Webhook de entrada** `POST /webhooks/whatsapp/{account_id}` — dedupe por
   `external_id` no Redis, persistir em `messages`, publicar evento SSE.
3. **Parser de `Message`** fixado contra um payload real capturado (passo 8).
4. **Conexão por QR no painel** — `connect` + polling de `status`, resolvendo a
   lacuna 03 (a v1 só tem o QR no modo demo).
5. **Alinhar o stub** (`cmd/uazapistub`) ao formato real: `senderName` em vez de
   `pushName`, envelope `{EventType, token}`, timestamp em ms.
