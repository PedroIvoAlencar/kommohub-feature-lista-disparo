# Integração OLX — plano

Segunda integração do [módulo de integrações](integracoes.md), no mesmo desenho do Mercado Livre: serviço próprio, protocolo assinado com o núcleo, ligada por conta. **Começa depois da fase E do Mercado Livre** (decisão de 16/10/2026): o chat da OLX reaproveita o canal genérico, a conversa de integração e a saída que as fases B–D do Mercado Livre constroem.

## Decisões

- **App:** cada cliente cadastra o seu na OLX e cola `client_id` e `client_secret` no painel, como no Mercado Livre. O cadastro é por e-mail para `suporteintegrador@olxbr.com` (nome do cliente, nome e descrição da aplicação, site, telefone, e-mail e até 3 URLs de retorno); a OLX devolve as credenciais.
- **Escopo da v1:** chat no inbox, IA respondendo o chat (interruptor por conta, nasce desligado), leads viram card, status dos anúncios.
- **OLX e WhatsApp não se cruzam.** O comprador da OLX vem com telefone, mas a conversa e o card dele são do canal OLX, mesmo que a pessoa também fale pelo WhatsApp. Pode haver dois cards para a mesma pessoa — é a escolha, não um bug. Dentro do canal OLX, a regra do card mais antigo vale normalmente, e card com conversa nunca é apagado.

## O que a API da OLX dá — e o que não dá

| Recurso | Como funciona | Fonte |
|---|---|---|
| OAuth | Authorization code em `auth.olx.com.br/oauth`; escopos `basic_user_info`, `autoupload`, `autoservice`, `chat`. O código vale 10 min. A troca é `POST auth.olx.com.br/oauth/token` (form) e devolve só `access_token` e `token_type`. **Sem refresh token e sem validade documentada.** Sem PKCE documentado. Nome e e-mail do vendedor: `POST apps.olx.com.br/oauth_api/basic_user_info {access_token}` → `user_name`, `user_email` (sem id). | [oauth](https://developers.olx.com.br/anuncio/api/oauth.html), [oauth do chat](https://developers.olx.com.br/chat/oauth_chat.html) |
| Chat (entrada) | `POST /autoservice/v1/chat {webhook}` por vendedor (201 cria, 200 troca); `DELETE` no mesmo caminho desfaz (400 quando não havia). Sem consulta. A OLX faz POST com `chatId`, `message`, `senderType`, `email`, `name`, `phone`, `messageTimestamp`, `messageId`, `origin` (`buyer`/`seller`), `listId`. **Sem assinatura**; IP de saída da OLX: `54.162.151.93`. | [receber](https://developers.olx.com.br/chat/receive_message.html) |
| Chat (saída) | `POST /autoservice/v1/chat/send {textMessage, messageId, chatId}`. Sem limite de caracteres nem janela documentados. | [responder](https://developers.olx.com.br/chat/send_message.html) |
| Leads | `POST /autoservice/v1/lead {url, token}` por vendedor, que devolve o `id` do cadastro; `GET`/`PUT`/`DELETE /lead/{id}`. A OLX faz POST de um lead por vez (`source`: `whatsapp`/`telefone`/`chat`/`financing`/`olx`, `listId`, `linkAd`, `name`, `email`, `phone`, `message`, `createdAt`, `externalId`, `buyerHistory`), com o `token` no `Authorization`. **Sem reenvio; prazo de 5 s.** | [ativar](https://developers.olx.com.br/lead/how_to.html), [formato](https://developers.olx.com.br/lead/leads.html) |
| Status de anúncio | `POST /autoservice/v1/notification {method, url, media_type, token}` (beta), tipo único `AD_STATUS`, que devolve o `id`; `GET`/`PUT`/`DELETE /notification/{id}` (a página mostra `PUT` no exemplo do `DELETE`). Só cobre anúncio **enviado por importação** (autoupload). | [notificações](https://developers.olx.com.br/webhooks/notifications_configuration.html) |
| Anúncios | `GET /autoupload/v1/published` devolve só `id`, `list_id` e `status` — **sem título nem preço**. Por isso a OLX não vira catálogo da IA. | [publicados](https://developers.olx.com.br/anuncio/api/published_ads.html) |

## Desenho

- **Serviço:** `cmd/integracao-olx`, código em `internal/integracao/olx/`, schema `integracao_olx`, migrations sob o cadeado **7364503**. Mesmo molde do Mercado Livre: app selado por conta, conexões, `oauth_pendentes`, caixa de entrada (`notificacoes`), fila de saída (`eventos_saida`).
- **Rotas públicas** (prefixo `/integracao-olx`): `/oauth/retorno`, `/chat/{segredo}`, `/leads/{segredo}`, `/anuncios/{segredo}`, `/healthz`.
  - Como a OLX não assina o chat, **a URL é a credencial**: `segredo` são 32 bytes aleatórios por conexão, guardados como hash. O IP `54.162.151.93` é conferido quando `OLX_IPS_PERMITIDOS` estiver definido.
  - No lead, além da URL, o `token` cadastrado na OLX chega no `Authorization` e é conferido.
  - Toda entrada responde com um INSERT só (regra 1 de [integracoes.md](integracoes.md)). No lead isso pesa mais: a OLX não reenvia, então serviço fora do ar = lead perdido. Monitorar.
- **Conectar:** OAuth com escopos `basic_user_info chat autoservice autoupload`, depois `/users/me` equivalente (`basic_user_info`) para nome e e-mail do vendedor, depois cadastrar os três webhooks (chat, lead, notificação) com as URLs da conexão. **Desconectar:** `DELETE` nos três antes de marcar a conexão.
- **Token:** guardado selado e usado até a OLX responder 401; aí a conexão vira `expirada` e o painel avisa para reconectar. Confirmar a validade real com a OLX na homologação.
- **Identidade do comprador:** uma conversa por (conexão OLX, e-mail do comprador normalizado). Chat e lead do mesmo comprador caem na mesma conversa. Sem e-mail, cai no telefone; sem os dois, no `chatId`.

## Protocolo — o que muda

- **`Interlocutor`** ganha `email` e `telefone` (opcionais). Hoje só tem apelido.
- **Evento novo `lead`:** origem, anúncio (`listId`, link), mensagem, contato. Id de deduplicação `lead:<externalId>` (ou hash do corpo quando faltar).
- **Evento novo `anuncio`:** status novo de um anúncio. Id `anuncio:<id>:<status>:<quando>`.
- **Manifesto da OLX:** um tipo de thread, `chat`. Privada, várias respostas, a empresa não inicia, sem mídia, automações liberadas depois que o comprador falou. Limite de caracteres a confirmar.
- **Eco:** mensagem com `origin=seller` é o vendedor respondendo pelo site da OLX. Vira mensagem humana e tira a conversa da IA, como o eco do pós-venda do Mercado Livre.
- Fixtures novas em `protocolo/contrato/fixtures`.

## Núcleo

- Reaproveita da fase B–D do Mercado Livre: o canal genérico, `conversaDaIntegracao`, a saída por manifesto, a IA por conta, as automações por manifesto e a criação de card por evento.
- **Lead → card**, com a conta OLX com "lead vira card" ligado (as colunas `lead_por_pedido`/`etapa_do_pedido` servem às duas integrações; só o rótulo muda):
  - Com Kommo: card no card mais antigo **da conversa OLX**, ou novo com nome, telefone e e-mail. Tag "OLX". Nota com a origem do lead, o anúncio (link) e a mensagem.
  - Sem Kommo: a conversa é o lead.
  - Etapa por id (lacuna 11), só para frente.
- **Status de anúncio → notificação** no painel (categoria `integracao`): recusado e removido em destaque, publicado como informação.
- Migration: `olx` no CHECK de `integracoes_ativas`/`integracao_contas`, `canal` da conversa `+olx`, `LeadOrigin +olx`. Contrato: `IntegrationSlug +olx`, `ConversationChannel +olx`.

## Painel

- `components/integracoes/olx.tsx`, registrado em `DETALHES`, no molde do Mercado Livre: modal com abas **Contas** e **App da OLX**.
  - App: o passo a passo do cadastro por e-mail (com a URL de retorno para pedir no cadastro, copiável) e o formulário de `client_id`/`client_secret` (segredo só como dica).
  - Contas: IA responde o chat, lead vira card + etapa, de onde vêm os leads, avisos de anúncio recentes.
- Sem catálogo.

## Fases (cada uma pela homol)

1. **O1 — conexão.** Serviço, app por conta, OAuth, cadastro e remoção dos três webhooks, painel. Validação: vendedor de teste conectado; os três webhooks aparecem configurados na OLX. **Pronta na branch `integracoes-olx`** (16/10/2026). O que os webhooks entregam já fica guardado na caixa de entrada, esperando as fases seguintes.
2. **O2 — chat.** Entrada → conversa; resposta da equipe e da IA; eco do vendedor. Validação: mensagem pelo chat da OLX chega, resposta do painel aparece na OLX.
3. **O3 — leads.** Lead → conversa + card. Validação: lead de teste vira card na etapa configurada, uma vez só.
4. **O4 — status dos anúncios.** Validação: anúncio importado recusado gera notificação.

## A confirmar com a OLX (antes ou durante a O1)

- Validade do access token e se existe renovação.
- Limite de caracteres e janela de resposta do chat.
- O `messageId` do envio é o da mensagem respondida ou um id nosso (a página é ambígua).
- Valores reais de `senderType` (a página se contradiz).
- Se chat e leads exigem plano profissional do vendedor.
- O que a homologação do integrador pede. A OLX quer um endpoint de leads no ar para homologar — com "cada cliente cadastra o seu", cada cliente passa por isso.
