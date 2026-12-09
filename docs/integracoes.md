# Integrações

Como o KommoHub pluga outras plataformas (o Mercado Livre é a primeira) e como escrever a próxima. O porquê está na [decisão 14](decisoes.md#14-integrações-como-serviços-próprios-o-núcleo-segue-monólito-modular).

## O desenho

```
plataforma ──notificação──▶ serviço da integração ──evento assinado──▶ núcleo (api)
plataforma ◀──resposta───── serviço da integração ◀──chamada assinada── núcleo (api)
```

- **Cada integração é um binário** em `cmd/integracao-<slug>`, com o código em `internal/integracao/<slug>/` e um alvo próprio em `deploy/coolify/Dockerfile`.
- **O núcleo** guarda quem ligou o quê (`integracoes_ativas`) e o espelho das contas conectadas (`integracao_contas`). Conversas, leads, IA e automações continuam todos no núcleo.
- **O serviço** guarda o resto no schema dele (`integracao_<slug>`): o app que o cliente cadastrou na plataforma, os tokens selados, a caixa de entrada das notificações e a fila de saída para o núcleo.
- **O painel** só fala com o núcleo. O núcleo repassa ao serviço o que é dele (o app, a autorização, o diagnóstico).

## O protocolo

Tudo está em [`internal/integracao/protocolo`](../internal/integracao/protocolo), o único pacote que os dois lados importam:

- **Assinatura:** `X-Integracao-Timestamp` e `X-Integracao-Assinatura` (`v1=` + HMAC-SHA256 de `MÉTODO\nrota\ntimestamp\n` + corpo), janela de 5 minutos. O segredo é o mesmo nos dois lados: `SEGREDO_INTEGRACAO_<SLUG>` no núcleo e `SEGREDO_NUCLEO` no serviço.
- **Manifesto** (`GET /interno/manifesto`): nome, capacidades e as regras de cada tipo de thread. O núcleo guarda por 5 minutos.
- **Eventos** (`POST /webhooks/integracoes/{slug}` no núcleo): um por requisição, tipos `conexao`, `mensagem` e `pedido`.
  - O `id` é a chave de deduplicação e tem prefixo do tipo (`pergunta:13457`, `pedido:2000009834:paid`, `conexao:<vendedor>:<status>:<unix-nano>`).
  - O núcleo responde 200 também para evento repetido e para conta que removeu a integração; 400 é evento inválido (o serviço não repete); 401, 404 e 5xx o serviço repete com espera crescente.
- **Rotas do serviço** (porta interna, todas assinadas): `/interno/contas/{conta}/app`, `/conectar`, `/conexoes`, `/conexoes/{externa}`, `/conexoes/{externa}/sincronizar`, `/enviar` e `/catalogo`.
  - `POST /catalogo` recebe as contas externas com o catálogo ligado e devolve o endereço MCP e o token. A URL pode vir relativa; o núcleo a completa com o endereço interno do serviço.
- **Catálogo:** o serviço que declara `catalogo` no manifesto serve um MCP (JSON-RPC por HTTP) na porta interna, fora da assinatura, autorizado pelo token do endereço. O núcleo fala com ele pelo mesmo cliente do catálogo próprio da conta (`internal/adapter/mcp`). O catálogo próprio vence.
- **Erros do serviço:** 4xx com `{codigo, mensagem}`. A mensagem já vem escrita para o usuário e vai para a tela como está.
- **Fixtures:** [`protocolo/contrato/fixtures`](../internal/integracao/protocolo/contrato/fixtures) tem um exemplo de cada mensagem. Os testes do núcleo e do serviço leem as mesmas; mudar um campo de um lado quebra o teste do outro.

## Regras para escrever uma integração

1. **Responda a notificação com um insert só.** Plataforma que exige resposta rápida (o Mercado Livre: 500 ms) desliga o tópico de quem demora. Buscar o recurso e avisar o núcleo é trabalho do laço da caixa de entrada.
2. **Grave o evento antes de entregar.** `eventos_saida` primeiro, entrega depois: com o núcleo fora do ar, nada se perde. A reserva traz só o evento mais antigo de cada conta, então o estado chega na ordem em que aconteceu.
3. **Todo processamento é idempotente.** A plataforma reentrega, o serviço reentrega, e o núcleo processa de novo o evento registrado e não marcado como processado.
4. **Token rotativo se renova com a linha travada** (`SELECT … FOR UPDATE`), e o par novo é gravado na mesma transação. Duas renovações ao mesmo tempo gastariam o refresh duas vezes.
5. **Segredo só selado** (`crypto.Sealer`), com o contexto no AAD (`app:<conta>`, `access:<conexão>`). Nunca volta ao núcleo nem ao painel, só a dica.
6. **O schema é do serviço.** Migrations em `internal/integracao/<slug>/sql/`, aplicadas pelo serviço na partida, com `migrador.Destino` próprio. As tabelas têm FK para `public.accounts` com `ON DELETE CASCADE`.

## Cadeados (advisory locks) em uso

| Chave | Dono |
|---|---|
| 4919372 | `cmd/migrate` (goose, schema alvo) |
| 4919373 | `cmd/tick` |
| 7364501 | migrador de produção (`public.migracoes_aplicadas`) |
| 7364502 | migrations do serviço do Mercado Livre (`integracao_mercadolivre.migracoes_aplicadas`) |
| 7364503 | migrations do serviço da OLX (`integracao_olx.migracoes_aplicadas`) |

A próxima integração pega o 7364504.

## Mercado Livre

- **Código:** `cmd/integracao-mercadolivre`, `internal/integracao/mercadolivre/`.
- **App:** cada cliente cria o app dele no [DevCenter do Mercado Livre](https://developers.mercadolivre.com.br/devcenter) e cola no painel (*Integrações › Mercado Livre*) o ID e a chave secreta.
  - No app, ele cola a URL de retorno (`<URL_PUBLICA>/oauth/retorno`) e a URL de notificações (`<URL_PUBLICA>/notificacoes/<conta>`).
  - Tópicos: `questions`, `messages`, `orders_v2` e `items`. Escopos: `offline_access`, `read` e `write`.
- **Autorização:** OAuth com PKCE (S256). O `state` é um nonce aleatório, de uso único e válido por 15 minutos.
- **Ambientes:** homologação e produção precisam de apps diferentes, porque um app tem uma URL de notificação só.
- **Perguntas:** o tópico `questions` traz o id da pergunta; o serviço lê a pergunta, o anúncio e o apelido do comprador. A resposta vai por `POST /answers` (até 2.000 caracteres, pública, uma só). A cada 10 minutos o serviço confere `questions/search?status=UNANSWERED`.
- **Pós-venda:** o tópico `messages` traz o id de uma mensagem; dela se chega ao pacote da venda, lido inteiro (`/messages/packs/{pack}/sellers/{vendedor}?mark_as_read=false`). A resposta vai pelo mesmo caminho: 350 caracteres, só Latin-1.
  - Desde fevereiro de 2026, parte dessas conversas passa por um agente de IA do Mercado Livre. Nelas a mensagem chega com o id do agente (`3037675074` no Brasil) e a resposta vai para ele. O comprador de verdade se lê no pacote (`/packs/{id}` → `/orders/{id}`), e o agente aceita **uma mensagem por vez** (`uma_mensagem_por_vez` no manifesto).
  - Conversa bloqueada (mediação, pagamento, Full não entregue, 30 dias) vira o fio `bloqueada` com o motivo; o comprador escrevendo de novo reabre.
  - A conferência lê `/messages/unread?role=seller`.
- **Vendas:** o tópico `orders_v2` traz o id do pedido; cada status novo vira um evento `pedido:<id>:<status>`, e repetir o mesmo status não gera evento. A conferência lê `/orders/search` das últimas 48 horas.
  - O pedido não traz mais o nome do comprador, só o id. O apelido vem de `/users/{id}`.
  - No núcleo, só com **"Cada venda cria um lead"** ligado na conta conectada:
    - Cada estado da venda é registrado como evento na conversa do comprador.
    - O primeiro estado abre o card, ou reaproveita o que a conversa já tem. A venda que já nasce cancelada ou invalidada não abre card.
    - Com Kommo, o card novo nasce na etapa escolhida, identificado pelo apelido (`<apelido> no Mercado Livre`, já que não há telefone), com nota e a tag "Mercado Livre". O card que já existia anda até a etapa, só para frente e sempre no card mais antigo.
    - Sem Kommo, a conversa anda até a etapa.
    - Os estados seguintes (paga, cancelada) viram nota. Card com conversa nunca é apagado.
- **Catálogo:** com "Usar os anúncios como catálogo da IA" ligado, o agente busca nos anúncios ativos do vendedor (`buscar_produtos`: palavras, preço, só com estoque, novo ou usado) e confirma um anúncio por inteiro (`detalhes_do_produto`, lido na hora no Mercado Livre).
  - O serviço só mantém o catálogo de quem usa. Pedir o endereço marca o uso, e o laço do catálogo lê tudo de quem está em uso e nunca foi lido ou passou de um dia (`/users/{vendedor}/items/search?search_type=scan` + multiget `/items?ids=` de 20 em 20). Entre uma leitura e outra, o tópico `items` mantém preço e estoque.
  - Catálogo que o núcleo não pede há 7 dias deixa de ser atualizado. "Buscar o que ficou para trás" pede uma leitura completa nova.
  - A ferramenta "Buscar produtos (MCP)" do agente nasce desligada: a tela da integração lembra de ligá-la.
- **Fases:**
  1. fundação e conexão (no ar na homol);
  2. perguntas dos anúncios (pronta na branch);
  3. mensagens pós-venda (pronta na branch);
  4. pedido vira lead (pronta na branch);
  5. anúncios como catálogo (pronta na branch).

## OLX

Decisões, o que a API da OLX dá e não dá, e as fases: [plano-integracao-olx.md](plano-integracao-olx.md).

- **Código:** `cmd/integracao-olx`, `internal/integracao/olx/`.
- **App:** cada cliente pede o app à OLX por e-mail (`suporteintegrador@olxbr.com`) e cola no painel o `client_id` e o `client_secret`. No pedido vai a URL de retorno (`<URL_PUBLICA>/oauth/retorno`).
- **Autorização:** OAuth sem PKCE (a OLX não documenta), escopos `basic_user_info chat autoservice autoupload`. O `state` é um nonce de uso único, válido por 15 minutos.
- **Token:** a OLX não documenta validade nem renovação. Ele vale até ela responder 401; aí a conexão expira e o painel pede para reconectar.
- **Vendedor:** a OLX só devolve nome e e-mail (`POST /oauth_api/basic_user_info`, com o token no corpo). O id do vendedor para o núcleo é o hash do e-mail, para o e-mail não andar em rotas e logs.
  - Um vendedor só pode estar conectado em uma conta: o webhook do chat é um por vendedor, e conectar numa segunda conta tiraria o chat da primeira.
- **Webhooks:** ao conectar, o serviço cadastra os três na OLX: `POST /autoservice/v1/chat`, `/lead` e `/notification`. Lead e notificação devolvem um id, que é por onde se desfaz.
  - A OLX não assina nada. Cada conexão tem um segredo aleatório na URL (`/chat/<segredo>`, `/leads/<segredo>`, `/anuncios/<segredo>`), guardado selado e como hash. O lead e o aviso de anúncio trazem também o token combinado no `Authorization`; com o token errado, a entrega é recusada.
  - `OLX_IPS_PERMITIDOS` restringe a origem quando definido (o último endereço do `X-Forwarded-For`).
  - O que a OLX recusar no cadastro fica no motivo da conta, e "Conferir os webhooks na OLX" tenta de novo.
- **Entrada:** cada entrega vira uma linha em `entradas` (um insert e a resposta), deduplicada pelo `messageId` do chat, pelo `externalId` do lead ou pelo hash do corpo. A OLX não reenvia o lead, então nada é decidido antes de guardar.
- **Fases:**
  1. conexão (pronta na branch);
  2. chat;
  3. leads;
  4. status dos anúncios.

  Até a fase de cada um, o que os webhooks entregam fica guardado na caixa, esperando processamento.

## Hermes

Os modelos de IA da própria ZielHub: o LiteLLM do ambiente zielhub (`ia.zielhub.com`, com o Qwen local). É uma integração **nativa** do núcleo, sem serviço próprio nem contas conectadas.

- **Instalação:** `HERMES_BASE_URL` (o LiteLLM no formato da OpenAI, `https://ia.zielhub.com/v1`), `HERMES_CHAVE_ADMIN` (a master key do LiteLLM, que gera as chaves das contas), `HERMES_API_KEY` (a chave virtual da instalação, a reserva) e `HERMES_MODELO_RAPIDO` (o modelo das tarefas internas, opcional). Sem `HERMES_BASE_URL`, o card não aparece. O endereço nunca vem da conta.
- **Conta:** ligar é a linha em `integracoes_ativas` (migration 027). Com `HERMES_CHAVE_ADMIN`, ligar já gera no LiteLLM uma chave virtual só da conta (`POST /key/generate`, apelido `kommohub-<conta>`) e a guarda como `hermes_key`: ninguém cola nada, e o LiteLLM mede o consumo de cada cliente à parte. Conta ligada antes disso ganha a chave na primeira chamada. A geração é uma por conta mesmo com pedidos juntos (advisory lock `hermes-chave:<conta>`), e "Gerar nova chave" apaga a anterior no LiteLLM. Se o LiteLLM falhar, vale a `HERMES_API_KEY`.
- **Sem a chave de administrador:** a conta pode colar a própria chave virtual (`hermes_key`); sem ela, vale a da instalação.
- **Modelos:** com o Hermes ligado, os modelos de conversa que a chave enxerga entram no seletor do Agente IA, gravados como `hermes/<apelido>`. O prefixo decide o provedor (`agent.ProvedorDoModelo`), e o adaptador (`internal/adapter/llm/hermes.go`) o tira antes de chamar o LiteLLM.
- **Tudo da conta vai para o Hermes:** a conversa, a mensagem das automações, a ficha (no modelo do agente), o resumo, o digest e a intenção (no modelo rápido, quando houver). A transcrição de áudio continua na OpenAI.
- **Corpo mínimo:** só `temperature`, `max_tokens`, `tools` e `tool_choice`. O `<think>…</think>` do Qwen sai antes da resposta chegar ao lead.
- **"Testar o Hermes":** lista os modelos e faz uma chamada de ferramenta forçada com ida e volta. Sem tool calling ligado no servidor do modelo, o agente não move card nem busca produto, e o teste diz isso.
- **Travas:** escolher um modelo do Hermes exige o Hermes na instalação, ligado na conta e com uma chave (409 `hermes_*`). Remover o Hermes, ou a chave da conta sem a da instalação nem a geração, com o agente num modelo dele é 409.
- **O Hermes Agent** (`hermes-ia`, com terminal e navegador) não atende leads: entram só os modelos do LiteLLM.

## Máquina de Vendas

O funil da conta medido: quanto do que entra vira venda, onde vaza e quanto o lead espera pela resposta. Integração **nativa**, como o Hermes: aparece em toda instalação, não tem serviço nem contas conectadas, e ligar é a linha em `integracoes_ativas` (migration 030).

- **De onde vêm os números:** do histórico de etapa (`movimentos_de_etapa`, migration 029), que toda conta grava desde 26/10, ligada ou não. Ligar a Máquina mais tarde já encontra dados. O painel diz desde quando há histórico: antes disso o lead conta pela etapa em que está, não por onde passou.
- **O papel das etapas** (`maquina_etapas`): cada etapa vira `novo`, `em_conversa`, `qualificado`, `proposta`, `ganho`, `perdido` ou `ignorar`. Ao ligar, a Máquina sugere 142 → ganho e 143 → perdido em todo funil e a primeira etapa de cada funil → novo (marcados como sugeridos). O resto fica sem papel até alguém dizer. Conta que já tem mapa não recebe palpite: desligar guarda o mapa, e religar devolve o que estava.
- **Mudar o mapa** é do admin e troca o mapa inteiro (`PUT …/maquinadevendas/stage-map`). Funil com papel e sem etapa de ganho é 422 `won_stage_missing`: a conversão dele sairia zero sem motivo aparente.
- **O funil do painel é de coorte:** das conversas criadas no período (dias no fuso do painel), até onde cada uma chegou. Vale a maior etapa com papel por onde passou ou em que está; chegar a Proposta conta como ter passado por Qualificado. Perdido é quem está numa etapa de perda agora.
- **Ganhos são do período:** a primeira entrada da conversa numa etapa de ganho cai no período. Voltar a Ganho depois de sair não conta de novo. A receita soma `conversations.valor_centavos`, o `price` do card que chega nos webhooks `add_lead` e `status_lead` do Kommo (em reais, guardado em centavos). Ganho sem valor entra em `without_value`.
- **Primeira resposta:** nas conversas da coorte que o lead começou, do primeiro `in` até o primeiro `out` da IA ou da equipe (fala de sistema não conta). A conversa sem resposta entra com o tempo que já esperou até o fim do período: deixá-la de fora faria o pior atendimento sumir da mediana.
- **Filtros:** período (até 366 dias), funil (quem está ou passou por ele) e canal. Desligada, o painel responde 409 `sales_machine_not_enabled`.
