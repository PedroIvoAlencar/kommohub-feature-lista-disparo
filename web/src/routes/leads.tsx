import { keepPreviousData } from '@tanstack/react-query'
import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { ExternalLink, MessageSquare, Plus } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { useListContacts } from '@/api/gen/endpoints/contacts/contacts'
import { useListAssignees } from '@/api/gen/endpoints/conversations/conversations'
import { useListLeads } from '@/api/gen/endpoints/leads/leads'
import { useListAllStages, useListPipelines } from '@/api/gen/endpoints/pipelines/pipelines'
import type { Contact, Lead, ListLeadsParams } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { FormularioDoCadastro } from '@/components/cadastro/formulario'
import { ListagemDoCadastro, type Coluna } from '@/components/cadastro/listagem'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { PageHeader, PageShell } from '@/components/ui/page-header'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { TableCell } from '@/components/ui/table'
import { formatarRelativo } from '@/lib/date'
import { usePodeEditarLeads } from '@/lib/permissoes'
import { formatarTelefone } from '@/lib/telefone'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { panelRoute } from '@/routes/panel'
import {
  contatosSearchSchema,
  LEAD_ORIGENS,
  LEADS_NA_FILA,
  leadsSearchSchema,
} from '@/routes/search'

const POR_PAGINA = 30

/** Sentinela de "todos" nos filtros — o Radix não aceita valor vazio. */
const TODOS = '__todos__'

/* ── Leads ──────────────────────────────────────────────────────────────── */

/**
 * O cadastro da conta, na visão do funil: quem chegou pelo WhatsApp, quem veio
 * de planilha e quem foi cadastrado à mão. Em conta solo e em conta Kommo.
 */
export const leadsRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/leads',
  validateSearch: leadsSearchSchema,
  component: LeadsPage,
})

function LeadsPage() {
  const { t } = useTranslation()
  const search = leadsRoute.useSearch()
  const navigate = useNavigate({ from: leadsRoute.fullPath })
  const accountId = useResolvedAccountId()
  const podeEditar = usePodeEditarLeads()

  const params = useMemo<ListLeadsParams>(
    () => ({
      page: search.page,
      per_page: POR_PAGINA,
      ...(search.q ? { q: search.q } : {}),
      ...(search.etapa ? { stage_id: search.etapa } : {}),
      ...(search.responsavel === LEADS_NA_FILA
        ? { unassigned: true }
        : search.responsavel
          ? { assignee_user_id: search.responsavel }
          : {}),
      ...(search.origem ? { origin: search.origem } : {}),
    }),
    [search.page, search.q, search.etapa, search.responsavel, search.origem],
  )
  const query = useListLeads(accountId ?? '', params, {
    query: { enabled: accountId !== null, placeholderData: keepPreviousData, retry: tentarSalvoNaoImplementado },
  })
  const pagina = dados(query.data)
  const itens = useMemo(() => pagina?.items ?? [], [pagina])

  const irPara = useCallback(
    (mudanca: Partial<typeof search>, resetarPagina = true) => {
      void navigate({
        search: (prev) => ({ ...prev, ...(resetarPagina ? { page: 1 } : {}), ...mudanca }),
        replace: true,
      })
    },
    [navigate],
  )

  const colunas: Coluna[] = [
    { chave: 'nome', rotulo: t('pages.leads.colunaNome') },
    { chave: 'telefone', rotulo: t('pages.leads.colunaTelefone'), ocultarEstreito: true },
    { chave: 'etapa', rotulo: t('pages.leads.colunaEtapa') },
    { chave: 'responsavel', rotulo: t('pages.leads.colunaResponsavel'), ocultarEstreito: true },
    { chave: 'criado', rotulo: t('pages.leads.colunaCriado'), ocultarEstreito: true },
    { chave: 'acoes', rotulo: '' },
  ]

  return (
    <PageShell>
      <PageHeader
        title={t('pages.leads.title')}
        subtitle={t('pages.leads.subtitle')}
        actions={
          podeEditar ? (
            <Button size="sm" onClick={() => irPara({ novo: true, lead: undefined }, false)}>
              <Plus className="size-4" />
              {t('pages.cadastro.novoLead')}
            </Button>
          ) : null
        }
      />
      <ListagemDoCadastro<Lead>
        busca={search.q ?? ''}
        aoBuscar={(q) => irPara({ q: q === '' ? undefined : q })}
        placeholderBusca={t('pages.leads.searchPlaceholder')}
        filtros={<FiltrosDeLeads accountId={accountId} search={search} irPara={irPara} />}
        colunas={colunas}
        itens={itens}
        chaveDoItem={(l) => l.id}
        rotuloDaLinha={(l) => t('pages.cadastro.abrirCadastroDe', { nome: l.name })}
        aoAbrir={(l) => irPara({ lead: l.id, novo: undefined }, false)}
        linha={(l) => <LinhaLead lead={l} />}
        carregando={query.isPending && accountId !== null}
        erro={query.error}
        total={pagina?.total ?? 0}
        pagina={search.page}
        porPagina={POR_PAGINA}
        temProxima={pagina?.has_next ?? false}
        aoPaginar={(p) => irPara({ page: p }, false)}
        vazioTitulo={t('pages.leads.emptyTitle')}
        vazioDescricao={t('pages.leads.emptyBody')}
        acaoVazio={
          podeEditar ? (
            <Button size="sm" onClick={() => irPara({ novo: true }, false)}>
              {t('pages.cadastro.novoLead')}
            </Button>
          ) : undefined
        }
      />
      {accountId ? (
        <FormularioDoCadastro
          tipo="lead"
          accountId={accountId}
          id={search.novo ? undefined : search.lead}
          aberto={search.novo || search.lead !== undefined}
          somenteLeitura={!podeEditar}
          onFechar={() => irPara({ lead: undefined, novo: undefined }, false)}
          onAbrirExistente={(id) => irPara({ lead: id, novo: undefined }, false)}
        />
      ) : null}
    </PageShell>
  )
}

function FiltrosDeLeads({
  accountId,
  search,
  irPara,
}: {
  accountId: string | null
  search: ReturnType<typeof leadsRoute.useSearch>
  irPara: (mudanca: Partial<ReturnType<typeof leadsRoute.useSearch>>) => void
}) {
  const { t } = useTranslation()
  const ligado = { query: { enabled: accountId !== null } }
  const etapasQuery = useListAllStages(accountId ?? '', ligado)
  const funisQuery = useListPipelines(accountId ?? '', ligado)
  const membrosQuery = useListAssignees(accountId ?? '', ligado)
  const etapas = useMemo(() => {
    const nomeDoFunil = new Map((dados(funisQuery.data) ?? []).map((f) => [f.id, f.name]))
    return (dados(etapasQuery.data) ?? []).map((e) => ({
      id: e.id,
      rotulo: `${nomeDoFunil.get(e.pipeline_id) ?? '—'} › ${e.name}`,
    }))
  }, [etapasQuery.data, funisQuery.data])
  const membros = dados(membrosQuery.data)?.items ?? []

  return (
    <>
      <Select value={search.etapa ?? TODOS} onValueChange={(v) => irPara({ etapa: v === TODOS ? undefined : v })}>
        <SelectTrigger className="w-auto min-w-44" aria-label={t('pages.leads.filtroEtapa')}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={TODOS}>{t('pages.leads.todasEtapas')}</SelectItem>
          {etapas.map((e) => (
            <SelectItem key={e.id} value={e.id}>
              {e.rotulo}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Select
        value={search.responsavel ?? TODOS}
        onValueChange={(v) => irPara({ responsavel: v === TODOS ? undefined : v })}
      >
        <SelectTrigger className="w-auto min-w-40" aria-label={t('pages.leads.filtroResponsavel')}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={TODOS}>{t('pages.leads.todosResponsaveis')}</SelectItem>
          <SelectItem value={LEADS_NA_FILA}>{t('pages.cadastro.naFila')}</SelectItem>
          {membros.map((m) => (
            <SelectItem key={m.user_id} value={m.user_id}>
              {m.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Select
        value={search.origem ?? TODOS}
        onValueChange={(v) => irPara({ origem: v === TODOS ? undefined : (v as (typeof LEAD_ORIGENS)[number]) })}
      >
        <SelectTrigger className="w-auto min-w-36" aria-label={t('pages.leads.filtroOrigem')}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={TODOS}>{t('pages.leads.todasOrigens')}</SelectItem>
          {LEAD_ORIGENS.map((o) => (
            <SelectItem key={o} value={o}>
              {t(`pages.cadastro.origem.${o}`)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </>
  )
}

function LinhaLead({ lead }: { lead: Lead }) {
  const { t } = useTranslation()
  return (
    <>
      <TableCell>
        <span className="flex flex-col gap-0.5">
          <span className="font-medium">{lead.name}</span>
          <EstadoDoCadastro origem={lead.origin} aguardando={lead.waiting_first_contact} consentimento={lead.consent} />
        </span>
      </TableCell>
      <TableCell className="hidden tabular-nums text-muted-foreground md:table-cell">
        {formatarTelefone(lead.phone) || '—'}
      </TableCell>
      <TableCell>
        {lead.stage_label ? <Badge tone="neutral">{lead.stage_label}</Badge> : <span className="text-muted-foreground">—</span>}
      </TableCell>
      <TableCell className="hidden text-muted-foreground md:table-cell">
        {lead.assignee_name ?? t('pages.cadastro.naFila')}
      </TableCell>
      <TableCell className="hidden text-muted-foreground md:table-cell">{formatarRelativo(lead.created_at)}</TableCell>
      <TableCell className="text-right">
        <AtalhosDaLinha id={lead.id} nome={lead.name} temConversa={lead.has_messages} kommoUrl={lead.kommo_url} />
      </TableCell>
    </>
  )
}

/* ── Contatos ───────────────────────────────────────────────────────────── */

/** As mesmas pessoas de Leads, na visão de contato. */
export const contatosRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/contatos',
  validateSearch: contatosSearchSchema,
  component: ContatosPage,
})

function ContatosPage() {
  const { t } = useTranslation()
  const search = contatosRoute.useSearch()
  const navigate = useNavigate({ from: contatosRoute.fullPath })
  const accountId = useResolvedAccountId()
  const podeEditar = usePodeEditarLeads()

  const params = useMemo(
    () => ({ page: search.page, per_page: POR_PAGINA, ...(search.q ? { q: search.q } : {}) }),
    [search.page, search.q],
  )
  const query = useListContacts(accountId ?? '', params, {
    query: { enabled: accountId !== null, placeholderData: keepPreviousData, retry: tentarSalvoNaoImplementado },
  })
  const pagina = dados(query.data)
  const itens = useMemo(() => pagina?.items ?? [], [pagina])

  const irPara = useCallback(
    (mudanca: Partial<typeof search>, resetarPagina = true) => {
      void navigate({
        search: (prev) => ({ ...prev, ...(resetarPagina ? { page: 1 } : {}), ...mudanca }),
        replace: true,
      })
    },
    [navigate],
  )

  const colunas: Coluna[] = [
    { chave: 'nome', rotulo: t('pages.contatos.colunaNome') },
    { chave: 'telefone', rotulo: t('pages.contatos.colunaTelefone') },
    { chave: 'email', rotulo: t('pages.contatos.colunaEmail'), ocultarEstreito: true },
    { chave: 'etapa', rotulo: t('pages.contatos.colunaEtapa'), ocultarEstreito: true },
    { chave: 'criado', rotulo: t('pages.contatos.colunaCriado'), ocultarEstreito: true },
    { chave: 'acoes', rotulo: '' },
  ]

  return (
    <PageShell>
      <PageHeader
        title={t('pages.contatos.title')}
        subtitle={t('pages.contatos.subtitle')}
        actions={
          podeEditar ? (
            <Button size="sm" onClick={() => irPara({ novo: true, contato: undefined }, false)}>
              <Plus className="size-4" />
              {t('pages.cadastro.novoContato')}
            </Button>
          ) : null
        }
      />
      <ListagemDoCadastro<Contact>
        busca={search.q ?? ''}
        aoBuscar={(q) => irPara({ q: q === '' ? undefined : q })}
        placeholderBusca={t('pages.contatos.searchPlaceholder')}
        colunas={colunas}
        itens={itens}
        chaveDoItem={(c) => c.id}
        rotuloDaLinha={(c) => t('pages.cadastro.abrirCadastroDe', { nome: c.name })}
        aoAbrir={(c) => irPara({ contato: c.id, novo: undefined }, false)}
        linha={(c) => <LinhaContato contato={c} />}
        carregando={query.isPending && accountId !== null}
        erro={query.error}
        total={pagina?.total ?? 0}
        pagina={search.page}
        porPagina={POR_PAGINA}
        temProxima={pagina?.has_next ?? false}
        aoPaginar={(p) => irPara({ page: p }, false)}
        vazioTitulo={t('pages.contatos.emptyTitle')}
        vazioDescricao={t('pages.contatos.emptyBody')}
        acaoVazio={
          podeEditar ? (
            <Button size="sm" onClick={() => irPara({ novo: true }, false)}>
              {t('pages.cadastro.novoContato')}
            </Button>
          ) : undefined
        }
      />
      {accountId ? (
        <FormularioDoCadastro
          tipo="contato"
          accountId={accountId}
          id={search.novo ? undefined : search.contato}
          aberto={search.novo || search.contato !== undefined}
          somenteLeitura={!podeEditar}
          onFechar={() => irPara({ contato: undefined, novo: undefined }, false)}
          onAbrirExistente={(id) => irPara({ contato: id, novo: undefined }, false)}
        />
      ) : null}
    </PageShell>
  )
}

function LinhaContato({ contato }: { contato: Contact }) {
  return (
    <>
      <TableCell>
        <span className="flex flex-col gap-0.5">
          <span className="font-medium">{contato.name}</span>
          <EstadoDoCadastro origem={contato.origin} aguardando={contato.waiting_first_contact} consentimento={contato.consent} />
        </span>
      </TableCell>
      <TableCell className="tabular-nums text-muted-foreground">{formatarTelefone(contato.phone) || '—'}</TableCell>
      <TableCell className="hidden text-muted-foreground md:table-cell">{contato.email ?? '—'}</TableCell>
      <TableCell className="hidden text-muted-foreground md:table-cell">{contato.stage_label ?? '—'}</TableCell>
      <TableCell className="hidden text-muted-foreground md:table-cell">{formatarRelativo(contato.created_at)}</TableCell>
      <TableCell className="text-right">
        <AtalhosDaLinha id={contato.id} nome={contato.name} temConversa={contato.has_messages} kommoUrl={contato.kommo_url} />
      </TableCell>
    </>
  )
}

/* ── pedaços comuns ─────────────────────────────────────────────────────── */

/**
 * De onde a pessoa veio e se já falou. Quem chegou pelo WhatsApp não ganha
 * rótulo: é o normal, e rótulo em toda linha vira ruído.
 */
function EstadoDoCadastro({
  origem,
  aguardando,
  consentimento,
}: {
  origem: Lead['origin']
  aguardando: boolean
  consentimento: Lead['consent']
}) {
  const { t } = useTranslation()
  if (consentimento === 'opted_out') {
    return <span className="text-caption text-muted-foreground">{t('pages.cadastro.consentimento.pediuPararCurto')}</span>
  }
  if (aguardando) {
    return <span className="text-caption text-muted-foreground">{t(`pages.cadastro.aguardando.${origem}`)}</span>
  }
  if (origem === 'whatsapp') return null
  return <span className="text-caption text-muted-foreground">{t(`pages.cadastro.origem.${origem}`)}</span>
}

/** Atalhos que não abrem o cadastro: a conversa e o card no Kommo. */
function AtalhosDaLinha({
  id,
  nome,
  temConversa,
  kommoUrl,
}: {
  id: string
  nome: string
  temConversa: boolean
  kommoUrl?: string
}) {
  const { t } = useTranslation()
  return (
    // A linha inteira abre o cadastro; os atalhos não podem disparar isso.
    <span className="inline-flex items-center gap-1" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
      {temConversa ? (
        <Button asChild variant="ghost" size="icon" aria-label={t('pages.cadastro.abrirConversaDe', { nome })}>
          <Link to="/conversas" search={{ conversa: id }}>
            <MessageSquare className="size-4" />
          </Link>
        </Button>
      ) : null}
      {kommoUrl ? (
        <Button asChild variant="ghost" size="icon" aria-label={t('pages.cadastro.abrirNoKommoDe', { nome })}>
          <a href={kommoUrl} target="_blank" rel="noreferrer">
            <ExternalLink className="size-4" />
          </a>
        </Button>
      ) : null}
    </span>
  )
}
