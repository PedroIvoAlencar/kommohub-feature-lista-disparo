# Plano de SEO e da LP de venda com cadastro

Pedido: um planejamento de SEO e uma LP que **venda a estrutura** e onde o
**cliente se cadastre e use**.

Ahrefs e Semrush não estão conectados nesta instalação — precisam de autorização
OAuth, que não dá para fazer numa sessão não interativa. Volume e dificuldade
abaixo são **estimativa fundamentada em busca**, não número de ferramenta.

---

## Resumo

A pesquisa mudou uma coisa importante do plano anterior: **o mercado de "agente
de IA para WhatsApp" está saturado**. Senhor Agente, Chatvolt, WiiChat,
Atendente.AI, Whazing e Chatsac disputam o mesmo termo, todos com 7 a 14 dias
grátis sem cartão, e a Meta lançou IA nativa e gratuita dentro do próprio
WhatsApp Business. Entrar por ali é comprar briga cara contra gente com verba de
mídia e um ano de conteúdo publicado.

A posição defensável é outra, e ela é praticamente nossa: **o agente que trabalha
dentro do Kommo**. Os concorrentes trazem o próprio CRM — o cliente teria que
trocar. Quem já usa Kommo e está insatisfeito com o Salesbot não quer trocar de
CRM; quer que o CRM que ele já paga funcione melhor.

As três prioridades:

1. **Vender "para quem já usa Kommo"**, não "agente de IA para WhatsApp".
2. **Ocupar os modificadores de problema** — salesbot travando, automação que não
   responde, lead que some no funil.
3. **Construir a página de agências**, que é o segmento com maior ticket e menor
   concorrência de conteúdo.

Avaliação geral: fundação boa, **um bloqueio de produto** (não existe cadastro
self-service) e nenhum conteúdo publicado ainda.

---

## Oportunidades de palavra-chave

| Palavra-chave | Dificuldade | Oportunidade | Posição hoje | Intenção | Formato |
|---|---|---|---|---|---|
| agente de ia para kommo | baixa | **alta** | — | comercial | LP principal |
| salesbot kommo limitações | baixa | **alta** | — | informacional | comparativo |
| salesbot vs agente de ia | baixa | **alta** | — | comercial | comparativo |
| kommo salesbot não responde | baixa | **alta** | — | informacional | artigo de solução |
| kommo crm whatsapp ia | média | **alta** | — | comercial | LP principal |
| automação whatsapp kommo | média | **alta** | — | comercial | guia |
| ~~crm para agência multiconta whatsapp~~ | baixa | atendida | — | comercial | seção #agencias na LP, com a tela de contas como prova (18/08) |
| ia que preenche campo do crm | baixa | **alta** | — | informacional | artigo |
| qualificação de lead por ia no whatsapp | média | **alta** | — | comercial | pilar |
| ia move card no funil automaticamente | baixa | média | — | informacional | artigo |
| whatsapp qr code ou api oficial | média | média | — | informacional | guia |
| integração kommo whatsapp | alta | média | — | comercial | guia |
| chatbot whatsapp kommo | média | média | — | comercial | LP |
| como treinar agente de ia atendimento | média | média | — | informacional | guia |
| parceiro kommo brasil | baixa | média | — | navegacional | página de parceria |
| agente de ia para whatsapp | **alta** | baixa | — | comercial | — evitar |
| chatbot whatsapp grátis | alta | baixa | — | comercial | — evitar |
| kommo crm preço | alta | baixa | — | comercial | — não é nosso |
| kommo crm | **alta** | baixa | — | navegacional | — não é nosso |

As quatro últimas estão na tabela para registrar que foram avaliadas e
descartadas. "agente de ia para whatsapp" é o termo que todo concorrente compra;
"kommo crm" é marca de terceiro e busca navegacional.

---

## Problemas de página

A LP existe em `marketing/index.html` e ainda não foi publicada.

| Página | Problema | Gravidade | Correção |
|---|---|---|---|
| LP | **CTA "Criar conta" aponta para `/cadastro`, que não existe** | Crítico | Ver §Bloqueio. Enquanto não houver cadastro, apontar para contato |
| ~~LP · sem preço visível~~ | resolvido | — | Seção de cobrança explica as duas partes, sem valor inventado |
| LP | Sem prova — nenhum caso, número ou depoimento | Alto | Um caso real com número; não inventar |
| LP | Sem print do produto | Médio | O quadro da conversa anotada cobre a função de prova visual; um print do painel ainda ajudaria |
| ~~LP · sem og:image~~ | resolvido | — | `og.png` 1200×630 gerado, com `og:image:alt` |
| LP | Não publicada, sem Search Console | Crítico | Publicar e registrar no dia um |

---

## Lacunas de conteúdo

| Tema | Por que importa | Formato | Prioridade | Esforço |
|---|---|---|---|---|
| Salesbot vs agente de IA | O argumento central, e ninguém escreveu bem em pt-BR | Comparativo | **Alta** | 2h |
| Salesbot não responde: o que fazer | Busca de quem está com o problema agora | Solução | **Alta** | 2h |
| Como a IA preenche a ficha do Kommo | Diferencial concreto, quase sem concorrência | Guia | **Alta** | meio dia |
| Agência: um agente por cliente | Segmento de maior ticket | LP separada | **Alta** | meio dia |
| QR code ou API oficial da Meta | Dúvida de todo mundo que vai conectar | Guia | Média | 2h |
| Quanto custa rodar IA no atendimento | Fundo de funil, cria confiança no preço | Artigo | Média | meio dia |
| Glossário: salesbot, agente, LLM, tool | Captura cauda longa e sustenta o cluster | Glossário | Baixa | meio dia |

O agrupamento é um pilar — "atendimento com IA no Kommo" — com os artigos acima
apontando para ele e para a LP.

---

## Técnico

| Item | Estado | Detalhe |
|---|---|---|
| HTML estático, sem JS para renderizar | Passa | O painel é SPA; a LP não |
| Title 50 caracteres | Passa | Termo antes da marca |
| Meta description 147 caracteres | Passa | — |
| Um H1, hierarquia de H2 | Passa | — |
| JSON-LD SoftwareApplication + FAQPage | Passa | FAQ mira o "As pessoas também perguntam" |
| robots.txt e sitemap.xml | Passa | Apontam para zielhub.com |
| Canonical | Passa | `https://zielhub.com/` |
| HTTPS | Passa | ACM já emitido na zona |
| Responsivo, tema claro/escuro | Passa | — |
| `og:image` | Passa | `og.png` 1200×630, gerado a partir de `og.svg` |
| Imagens com alt | N/A | A página ainda não tem imagem |
| Core Web Vitals | Passa (previsto) | ~12 KB, sem fonte externa, sem script |
| Search Console | **Falha** | Não registrado |

---

## Comparação com concorrentes

| Dimensão | ZielHub | Senhor Agente | Chatvolt / WiiChat | Quem ganha |
|---|---|---|---|---|
| Integração nativa com Kommo | **sim** | não | não | **ZielHub** |
| Traz CRM próprio | não (usa o do cliente) | sim | sim | depende do cliente |
| Multiconta para agência | **sim** | parcial | parcial | **ZielHub** |
| Conteúdo publicado | **zero** | dezenas de páginas | dezenas | concorrentes |
| Autoridade de domínio | **nova** | estabelecida | estabelecida | concorrentes |
| Teste grátis sem cartão | a definir | 14 dias | 7–14 dias | concorrentes |
| Cadastro self-service | **não existe** | sim | sim | concorrentes |

A leitura honesta: perdemos em tudo que é tempo de estrada e ganhamos no encaixe
com Kommo. Por isso a estratégia não é competir no termo genérico — é ser a
resposta óbvia de um nicho onde os outros não entram.

---

## O bloqueio: não existe cadastro

A LP pede que o cliente "se cadastre e use". **O produto não permite isso hoje.**
Login é criado por um super admin, na mão; não há rota pública de cadastro, nem
criação de organização, nem trial.

Fazer o botão existir sem isso seria repetir o defeito que a própria v1 deixou
documentado: "manter conectado" e "esqueci minha senha" eram decorativos, e isso
está na lista de lacunas que a v2 nasceu para corrigir.

O que o cadastro exige, em ordem:

1. **Separação entre clientes pagantes** — hoje super admin enxerga a instalação
   inteira. É a §1 do [plano de cobrança](plano-cobranca.md), e nada de
   self-service pode subir antes dela.
2. **Rota pública de cadastro** — cria organização, primeiro usuário e trial, com
   e-mail verificado e limite de tentativas.
3. **Onboarding guiado** — conectar Kommo, conectar número, escrever o prompt. Sem
   isso o cliente cadastra e não chega a atender ninguém.
4. **Cobrança** — trial que termina em algum lugar.

**Enquanto isso não existe**, o CTA honesto é falar com alguém: WhatsApp ou
formulário. Converte menos e não mente. Quando o cadastro existir, é trocar o
destino de dois botões.

---

## Plano

**Nesta semana**
- Publicar a LP como estático em `zielhub.com` e registrar no Search Console.
- Trocar o CTA para contato real (WhatsApp), até existir cadastro.
- Escrever "Salesbot vs agente de IA" — maior oportunidade, 2 horas, argumento pronto.
- Criar a `og:image`.

**Neste trimestre**
- Os três artigos de problema e a LP de agências.
- Definir preço a partir da medição da fase 0 do plano de cobrança, e publicar a
  seção de planos com número.
- Construir o cadastro self-service, na ordem acima.
- Presença no ecossistema Kommo: comunidade, marketplace, agências parceiras. Um
  link de quem o Google já trata como autoridade no assunto vale mais que dez
  artigos nossos.

## Fontes

- [Guia de ferramentas de atendimento WhatsApp 2026 — Chatsac](https://blog.chatsac.com/atendimento-whatsapp-multiatendimento/ferramentas-de-atendimento-whatsapp/)
- [Senhor Agente](https://iaeo.com.br/senhor-agente) · [Chatvolt](https://www.chatvolt.ai/en-US) · [WiiChat](https://wiichat.com.br/) · [Whazing](https://www.whazing.com.br/)
- [Salesbot Kommo vs agente de IA](https://ventas-boost.com/en/blog/kommo-salesbot-vs-ai-agent/)
- [Clint vs HubSpot vs Kommo vs Zoho](https://www.clint.digital/blog/crm-para-whatsapp-brasil-2026/)
