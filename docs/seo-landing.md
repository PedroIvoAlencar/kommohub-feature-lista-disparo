# SEO da landing page — como aparecer junto do Kommo CRM

Alvo pedido: **rankear junto de "kommo crm" no Google Brasil**. Este documento
diz por que essa frase, do jeito literal, é a única do plano que eu não
perseguiria — e o que perseguir no lugar.

Dados de volume e dificuldade aqui são **estimativa**: Ahrefs e Semrush não estão
conectados nesta instalação. Com um deles ligado por MCP, a tabela abaixo passa a
sair com número em vez de faixa.

## Resumo

O produto tem uma vantagem de posicionamento rara: **o Kommo não tem agente de IA
nativo**, e o Salesbot é, nas palavras de quem compara, um *script player* — ótimo
quando a conversa segue os trilhos, fraco quando não segue. Isso não é opinião de
marketing, é a lacuna que o produto preenche.

As três prioridades, em ordem:

1. **Não disputar "kommo crm" de frente.** É termo de marca: o dono ganha sempre,
   e o resto da primeira página é comparativo e parceiro. Disputar consome
   conteúdo caro para chegar em quinto.
2. **Ocupar os modificadores**, que é onde mora a intenção de quem tem problema:
   "salesbot não responde", "agente de IA kommo", "kommo whatsapp automação".
3. **Entrar pelo ecossistema de parceiros**, que já ranqueia — a Comunidade Kommo
   Brasil, a calculadora de preços e agências parceiras aparecem em buscas de
   marca sem serem a Kommo.

## Por que "kommo crm" puro é a briga errada

Quem busca "kommo crm" quer o site do Kommo — é busca navegacional. O Google
resolve isso com o site oficial, o login e as redes da marca. Sobra pouco, e o
que sobra é ocupado por comparativos ("Clint vs Kommo") e parceiros.

Chegar lá custa meses de autoridade para captar visita que, na melhor hipótese,
já decidiu usar Kommo — que é justamente o **nosso pré-requisito**, não o nosso
concorrente. O tráfego que converte é o de quem já tem Kommo e está com um
problema específico.

Há um segundo motivo, e é jurídico: página que se apresenta como se fosse a marca
do outro é problema de marca registrada, não de SEO. Por isso a LP diz "para
Kommo CRM", nunca "Kommo CRM", e traz no rodapé que não há vínculo.

## Oportunidades de palavra-chave

| Palavra-chave | Dificuldade | Oportunidade | Intenção | Formato |
|---|---|---|---|---|
| agente de ia para kommo | baixa | **alta** | comercial | LP (esta) |
| salesbot kommo limitações | baixa | **alta** | informacional | artigo comparativo |
| kommo crm whatsapp ia | média | **alta** | comercial | LP |
| salesbot vs agente de ia | baixa | **alta** | comercial | comparativo |
| automação whatsapp kommo | média | **alta** | comercial | LP + guia |
| kommo salesbot não responde | baixa | **alta** | informacional | artigo de solução |
| integração kommo whatsapp | alta | média | comercial | guia |
| chatbot whatsapp kommo | média | média | comercial | LP |
| kommo crm preço | alta | baixa | comercial | — (não é nosso) |
| kommo crm alternativa | média | baixa | comercial | — (somos complemento) |
| ia que move card no funil | baixa | média | informacional | artigo |
| qualificação de lead por ia whatsapp | média | **alta** | comercial | pilar |
| preencher campo do crm automaticamente | baixa | média | informacional | artigo |
| whatsapp qr code vs api oficial | média | média | informacional | guia |
| crm para agência multiconta whatsapp | baixa | **alta** | comercial | LP para agências |

As de "oportunidade baixa" estão na tabela para ficar registrado que foram
avaliadas e descartadas — "kommo crm preço" traz quem quer o preço do Kommo, não
o nosso.

## O que a LP já resolve

| Item | Estado |
|---|---|
| `<title>` 50 caracteres, termo à frente da marca | ok |
| meta description 147 caracteres com o contraste do Salesbot | ok |
| um `<h1>`, seis `<h2>` em hierarquia | ok |
| palavra-alvo nos primeiros 100 caracteres do corpo | ok |
| JSON-LD `SoftwareApplication` + `FAQPage` | ok |
| HTML estático, sem JavaScript para renderizar conteúdo | ok |
| responsivo e com tema claro/escuro | ok |
| `robots.txt` e `sitemap.xml` | ok |
| canonical | ok — **precisa apontar para o domínio real** |

O `FAQPage` é a aposta com melhor retorno: as cinco perguntas foram escritas para
casar com o "As pessoas também perguntam" de quem pesquisa limitação do Salesbot.

## O que falta, e não é código

1. **O domínio é `zielhub.com`**, que já está na Route 53 da conta — a mesma zona
   que serve `kommohub.zielhub.com` para o painel. A marca da LP é **ZielHub**, e
   não KommoHub: o domínio kommohub não é nosso, e batizar o produto com a marca
   de quem a gente integra constrói tráfego em cima de um problema jurídico.

   Sobre "conseguir o kommohub de graça": não existe registro gratuito de `.com`
   nem de `.com.br`. O `.com.br` sai por volta de R$ 40/ano no registro.br, e um
   `.com` por preço parecido. O que é grátis é subdomínio de um domínio que já se
   tem — e é exatamente o que já está em uso. Se um dia o kommohub for comprado,
   ele entra como redirecionamento 301 para cá, e não como um segundo site: dois
   domínios com o mesmo conteúdo dividem a autoridade em vez de somá-la.
2. **Hospedar como estático**, separado do painel. O painel é uma SPA: bom para
   uso, ruim para indexação. LP e app no mesmo host brigam por rota.
3. **Prova real.** A LP não tem número de cliente, depoimento nem print — e eu não
   inventei nenhum. Um caso com número real ("X conversas atendidas, Y% sem
   humano") vale mais do que qualquer ajuste de tag.
4. **Search Console**, no dia um. Sem ele, ninguém sabe por qual palavra a página
   apareceu.

## Plano

**Nesta semana**
- Escolher o domínio e publicar a LP como estático.
- Registrar no Search Console e enviar o sitemap.
- Escrever o comparativo "Salesbot vs agente de IA" — é a página de maior
  oportunidade e a mais barata de fazer, porque o argumento já está na LP.

**Neste trimestre**
- Três artigos de problema: "salesbot não responde", "como o Kommo qualifica lead
  sozinho", "QR code ou API oficial".
- Uma LP separada para agências, mirando "crm para agência multiconta whatsapp".
- Presença no ecossistema: comunidade Kommo Brasil, marketplace do Kommo, e
  parceria com agências que já ranqueiam — link de quem o Google já entende como
  autoridade no assunto vale mais que dez artigos nossos.

## Fontes

- [Kommo CRM em 2026: preços, reputação e quando vale a pena](https://botaihub.com.br/ferramentas/kommo/)
- [Clint vs HubSpot vs Kommo vs Zoho: qual CRM para WhatsApp em 2026](https://www.clint.digital/blog/crm-para-whatsapp-brasil-2026/)
- [Salesbot Kommo vs agente de IA](https://ventas-boost.com/en/blog/kommo-salesbot-vs-ai-agent/)
- [The Power of Salesbot — Kommo](https://www.kommo.com/blog/auto-responder/)
- [Comunidade Kommo Brasil](https://comunidadekommobrasil.com/blog/chatbot-whatsapp-guia-kommo-crm-atendimento-24h)
