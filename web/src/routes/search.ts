import { z } from 'zod'

import { ConversationChannel, IntegrationSlug } from '@/api/gen/model'

/**
 * ── Estado de tela na URL ────────────────────────────────────────────────────
 *
 * Lacuna 28 do PLANO-V2: "Abas fora da URL — nenhuma tela é deep-linkável nem
 * sobrevive a refresh". No v1 cada tela guardava a aba e os filtros em
 * `useState`, então:
 *   • F5 devolvia o usuário para a primeira aba;
 *   • não dava para mandar "olha essa automação" por link;
 *   • voltar no navegador saía da tela inteira em vez de desfazer o filtro.
 *
 * Aqui todo estado de navegação é search param validado por zod, e o router
 * é a única fonte de verdade. Regras:
 *
 *   1. Todo campo tem `.catch(...)`. URL editada à mão ou link antigo degrada
 *      para o padrão em vez de derrubar a tela com erro de validação.
 *   2. Todo campo com padrão também tem `.default(...)`. Isso muda o tipo de
 *      ENTRADA do schema (a chave vira opcional) sem mexer na saída — é o que
 *      permite `<Link to="/agente" />` sem repetir os padrões em cada link,
 *      enquanto `useSearch()` continua devolvendo tudo preenchido.
 *   3. Filtro vazio é `undefined`, não string vazia — o router omite da URL e
 *      `/campos` fica limpo em vez de `/campos?q=&apenasIa=false`.
 *
 * Os schemas são passados direto para `validateSearch` (zod 4 implementa
 * Standard Schema), então o TanStack Router tipa os links a partir daqui.
 */

/** Texto de busca: some da URL quando vazio. */
const searchText = z.string().trim().min(1).optional().catch(undefined)

/** Identificador opcional (id de regra, de funil, de conversa). */
const optionalId = z.string().min(1).optional().catch(undefined)

/**
 * Booleano de checkbox. `z.coerce.boolean()` não serve: `Boolean('false')` é
 * `true`, e a URL sempre traz string.
 */
const boolParam = (fallback: boolean) =>
  z
    .union([z.boolean(), z.string()])
    .transform((value) =>
      typeof value === 'boolean' ? value : value === 'true',
    )
    .catch(fallback)
    .default(fallback)

const pageParam = z.coerce.number().int().min(1).catch(1).default(1)

/** Período compartilhado por dashboard, conversas, resumos e notificações. */
export const PERIODS = ['hoje', '7d', '30d', '90d'] as const
export type Period = (typeof PERIODS)[number]
const periodParam = z.enum(PERIODS).catch('7d').default('7d')

/* ── /login ─────────────────────────────────────────────────────────────── */

export const loginSearchSchema = z.object({
  /**
   * Para onde voltar depois de entrar.
   *
   * A regex é defesa contra open redirect: aceita `/conversas?id=1`, recusa
   * `//evil.com` e `https://evil.com`. Um campo `redirect` sem validação é o
   * caminho clássico para phishing em cima de tela de login.
   */
  redirect: z
    .string()
    .regex(/^\/(?!\/)/)
    .optional()
    .catch(undefined),
})
export type LoginSearch = z.infer<typeof loginSearchSchema>

/* ── /dashboard ─────────────────────────────────────────────────────────── */

export const dashboardSearchSchema = z.object({
  periodo: periodParam,
})

/* ── /contas ────────────────────────────────────────────────────────────── */

export const contasSearchSchema = z.object({
  q: searchText,
  modo: z.enum(['todos', 'kommo', 'solo']).catch('todos').default('todos'),
})

/** Wizard de conexão: dois modos (§2.1), e o passo também vive na URL. */
export const conectarSearchSchema = z.object({
  modo: z.enum(['kommo', 'solo']).catch('kommo').default('kommo'),
  passo: z.coerce.number().int().min(1).max(4).catch(1).default(1),
})

/* ── /funis ─────────────────────────────────────────────────────────────── */

export const funisSearchSchema = z.object({
  /** Funil selecionado. O v1 recarregava as etapas sem cache a cada troca. */
  funil: optionalId,
  /** Lista (edição de etapas) ou quadro (o kanban do CRM). */
  visao: z.enum(['lista', 'quadro']).catch('lista').default('lista'),
})

/* ── /campos ── DEMONSTRAÇÃO: 3 entidades ───────────────────────────────── */

export const CAMPO_ENTITIES = ['lead', 'contato', 'empresa'] as const
export type CampoEntity = (typeof CAMPO_ENTITIES)[number]

export const camposSearchSchema = z.object({
  /**
   * A entidade É a URL. `/campos?entidade=empresa` abre direto na aba de
   * empresa — no v1 isso era `useState('lead')` e não havia como linkar.
   */
  entidade: z.enum(CAMPO_ENTITIES).catch('lead').default('lead'),
  q: searchText,
  /** Só os campos com `ai_fill_enabled` (§2.4). */
  apenasIa: boolParam(false),
})
export type CamposSearch = z.infer<typeof camposSearchSchema>

/* ── /leads e /contatos ─────────────────────────────────────────────────── */

export const buscaPaginadaSearchSchema = z.object({
  q: searchText,
  page: pageParam,
})

export const LEAD_ORIGENS = ['whatsapp', 'import', 'manual', 'instagram', 'mercadolivre'] as const

/** Sentinela de "sem responsável" no filtro de Leads. */
export const LEADS_NA_FILA = 'fila'

/**
 * Leads: busca, filtros e o cadastro aberto são da URL — "os leads da planilha
 * de setembro na Proposta" é um link, e recarregar não fecha o formulário.
 */
export const leadsSearchSchema = z.object({
  q: searchText,
  page: pageParam,
  etapa: optionalId,
  /** Id do responsável ou LEADS_NA_FILA. */
  responsavel: z.string().max(64).optional().catch(undefined),
  origem: z.enum(LEAD_ORIGENS).optional().catch(undefined),
  /** Cadastro aberto para editar. */
  lead: optionalId,
  /** Formulário de cadastro novo aberto. */
  novo: boolParam(false),
})

export const contatosSearchSchema = z.object({
  q: searchText,
  page: pageParam,
  contato: optionalId,
  novo: boolParam(false),
})

/* ── /automacoes ── DEMONSTRAÇÃO: 2 abas ────────────────────────────────── */

export const AUTOMACAO_TABS = ['regras', 'publico'] as const
export type AutomacaoTab = (typeof AUTOMACAO_TABS)[number]

export const automacoesSearchSchema = z.object({
  /** `regras` = automações; `publico` = "Quem a IA atende" (filtro do v1). */
  tab: z.enum(AUTOMACAO_TABS).catch('regras').default('regras'),
  q: searchText,
  apenasAtivas: boolParam(false),
  /** Regra aberta para edição — torna o link "olha essa automação" possível. */
  regra: optionalId,
})
export type AutomacoesSearch = z.infer<typeof automacoesSearchSchema>

/* ── /agente ── DEMONSTRAÇÃO: 4 abas ────────────────────────────────────── */

export const AGENTE_TABS = [
  'prompt',
  'comportamento',
  'ferramentas',
  'produtos',
  'playground',
] as const
export type AgenteTab = (typeof AGENTE_TABS)[number]

export const agenteSearchSchema = z.object({
  tab: z.enum(AGENTE_TABS).catch('prompt').default('prompt'),
  /** Versão do prompt em visualização (§2.5, histórico versionado). */
  versao: optionalId,
})
export type AgenteSearch = z.infer<typeof agenteSearchSchema>

/* ── /followups ─────────────────────────────────────────────────────────── */

export const followupsSearchSchema = z.object({
  tab: z
    .enum(['cadencias', 'inscricoes'])
    .catch('cadencias')
    .default('cadencias'),
  cadencia: optionalId,
  status: z
    .enum(['todos', 'active', 'stopped', 'done'])
    .catch('todos')
    .default('todos'),
})

/* ── /conversas ─────────────────────────────────────────────────────────── */

export const CONVERSA_STATUS = [
  'todas',
  'ia_ativa',
  'com_humano',
  'handoff',
  'sem_resposta',
  'encerrada',
] as const
export type ConversaStatusFiltro = (typeof CONVERSA_STATUS)[number]

export const conversasSearchSchema = z.object({
  /**
   * Conversa aberta na coluna do meio — deep link direto para a thread.
   * O nome é `conversa`, e não `id`, porque numa tela que também pagina e
   * filtra "id" não diz de quem: `/conversas?status=handoff&conversa=<uuid>`
   * se lê sozinho.
   */
  conversa: optionalId,
  q: searchText,
  status: z.enum(CONVERSA_STATUS).catch('todas').default('todas'),
  etapa: optionalId,
  /**
   * Carteira em foco. Guarda o id do responsável, a sentinela de "sem dono" ou
   * nada (todos) — na URL, como os demais filtros, para "os leads da Karol"
   * ser um link que se manda no grupo.
   */
  responsavel: z.string().max(64).optional().catch(undefined),
  /**
   * Mostra SÓ os leads de planilha que ainda não escreveram. Desligado (o
   * padrão), o inbox os esconde: mil importados sem mensagem enterrariam quem
   * está falando de verdade. O quadro do funil mostra todos.
   */
  importados: boolParam(false),
  /** Só um canal (WhatsApp, Instagram, Mercado Livre); ausente, todos. */
  canal: z.enum(['whatsapp', 'instagram', 'mercadolivre']).optional().catch(undefined),
  periodo: periodParam,
  /**
   * A página é da URL porque a paginação é do servidor (lacuna 17): com 1.700
   * conversas, "página 3 do filtro handoff" precisa ser um link.
   */
  page: pageParam,
})
export type ConversasSearch = z.infer<typeof conversasSearchSchema>

/* ── /resumos ───────────────────────────────────────────────────────────── */

export const resumosSearchSchema = z.object({
  /** Aba: resumos por conversa ou a configuração do resumo diário. */
  tab: z
    .enum(['conversas', 'diario', 'diretrizes'])
    .catch('conversas')
    .default('conversas'),
  periodo: periodParam,
  auditoria: z
    .enum(['todas', 'conforme', 'alerta', 'violacao'])
    .catch('todas')
    .default('todas'),
  q: searchText,
})
export type ResumosTab = z.infer<typeof resumosSearchSchema>['tab']

/* ── /notificacoes ──────────────────────────────────────────────────────── */

export const notificacoesSearchSchema = z.object({
  tab: z.enum(['central', 'preferencias']).catch('central').default('central'),
  categoria: z
    .enum(['todas', 'erros', 'handoff', 'leads_quentes', 'sistema'])
    .catch('todas')
    .default('todas'),
  periodo: periodParam,
  apenasNaoLidas: boolParam(false),
})

/* ── /configuracoes ─────────────────────────────────────────────────────── */

export const configuracoesSearchSchema = z.object({
  secao: z
    .enum([
      'kommo',
      'ia',
      // A seção da IA se chamava `openai` quando só havia a chave da OpenAI.
      // Links e favoritos antigos continuam caindo nela, não no Kommo.
      'openai',
      'whatsapp',
      'instagram',
      'sync',
      'webhooks',
      'retencao',
      'distribuicao',
      'replicacao',
      'acessos',
      'chaves',
    ])
    .catch('kommo')
    .default('kommo')
    .transform((s) => (s === 'openai' ? 'ia' : s)),
  // A volta do OAuth do Instagram: o servidor manda o navegador para cá com o
  // resultado da conexão.
  instagram: z.string().optional().catch(undefined),
  instagram_erro: z.string().optional().catch(undefined),
})

/**
 * Integrações. `integracao` abre o detalhe de uma; `conectado` e `erro` são a
 * volta da autorização na plataforma — o serviço da integração manda o
 * navegador para cá com o resultado. O roteador lê `?conectado=1` como o
 * número 1, não como texto: o que importa é a presença, então os dois valem.
 */
export const ABAS_DA_INTEGRACAO = ['contas', 'app', 'painel', 'etapas'] as const
export type AbaDaIntegracao = (typeof ABAS_DA_INTEGRACAO)[number]

export const integracoesSearchSchema = z.object({
  integracao: z.enum(IntegrationSlug).optional().catch(undefined),
  // A aba do modal da integração. Vazia, a tela escolhe: o app enquanto não
  // estiver salvo, as contas depois.
  aba: z.enum(ABAS_DA_INTEGRACAO).optional().catch(undefined),
  conectado: z.union([z.string(), z.number(), z.boolean()]).optional().catch(undefined),
  erro: z.string().optional().catch(undefined),
  // Os filtros do painel da Máquina de Vendas. Sem padrão no schema: o
  // padrão entraria na URL de toda integração ao trocar de aba.
  periodo: z.enum(PERIODS).optional().catch(undefined),
  funil: optionalId,
  canal: z.enum(ConversationChannel).optional().catch(undefined),
})
export type IntegracoesSearch = z.infer<typeof integracoesSearchSchema>
export type FiltrosDoPainel = Pick<IntegracoesSearch, 'periodo' | 'funil' | 'canal'>

// ── Lista de disparo ────────────────────────────────────────────────
// `aba` é o estado da aba (lista / observacao), e `filtro` é o
// verificado/disparado. Ficam na URL pra a tela sobreviver a refresh
// (lacuna 28) e o botão voltar funcionar.

export const LISTA_DE_DISPARO_ABAS = ['lista', 'observacao'] as const
export type ListaDeDisparoAba = (typeof LISTA_DE_DISPARO_ABAS)[number]

export const LISTA_DE_DISPARO_FILTROS = [
  'todos',
  'nao_disparados',
  'disparados',
  'nao_verificados',
  'verificados',
] as const
export type ListaDeDisparoFiltro = (typeof LISTA_DE_DISPARO_FILTROS)[number]

export const listaDeDisparoSearchSchema = z.object({
  q: searchText,
  aba: z.enum(LISTA_DE_DISPARO_ABAS).catch('lista').default('lista'),
  filtro: z.enum(LISTA_DE_DISPARO_FILTROS).catch('todos').default('todos'),
  page: pageParam,
})
export type ListaDeDisparoSearch = z.infer<typeof listaDeDisparoSearchSchema>