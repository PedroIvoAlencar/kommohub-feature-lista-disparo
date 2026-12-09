import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { Building2, Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import { useGetMyPermissions } from '@/api/gen/endpoints/auth/auth'
import { usePodeConectarConta } from '@/lib/permissoes'
import type {
  Account,
  KommoStatus,
  PermissionsResponse,
  WhatsappStatus,
} from '@/api/gen/model'
import { dados } from '@/api/unwrap'
import { DialogoApagarConta } from '@/components/contas/dialogo-apagar-conta'
import { WizardConectar } from '@/components/contas/wizard-conectar'
import { Badge, type BadgeProps } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { EmptyState } from '@/components/ui/empty-state'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SkeletonTable } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatarRelativo } from '@/lib/date'
import { useBuscaNaUrl } from '@/lib/use-busca-na-url'
import { initials } from '@/lib/utils'
import { panelRoute } from '@/routes/panel'
import { conectarSearchSchema, contasSearchSchema } from '@/routes/search'

/**
 * §2.1 — a tabela de contas de cliente.
 *
 * Esta tela existe principalmente para corrigir a lacuna 05. No v1 a coluna
 * "Kommo" mostrava o papel do usuário, "Última sync" mostrava o botão Apagar e
 * três colunas mostravam `—` em produção. Aqui a regra é literal: **cada coluna
 * mostra o que o cabeçalho promete**, e quando o dado não existe o traço é uma
 * ausência de verdade, não um campo que ninguém ligou.
 *
 * A busca filtra no cliente de propósito: `GET /accounts` devolve as contas em
 * que o usuário tem membership — uma dúzia, não um catálogo. Aqui um round-trip
 * por tecla seria custo sem ganho. O oposto vale para `/conversas`, onde são
 * 1.700 registros e o filtro é do servidor (lacuna 17).
 */
export const contasRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/contas',
  validateSearch: contasSearchSchema,
  component: ContasPage,
})

/* ── Traduções de enum ────────────────────────────────────────────────────── */

/** Chaves do catálogo, não texto: `t()` recusa a chave que não existir. */
type ChaveStatus =
  | 'status.connected'
  | 'status.invalidToken'
  | 'status.unreachable'
  | 'status.notConfigured'
  | 'status.waitingScan'
  | 'status.disconnected'

interface EstiloBadge {
  tone: BadgeProps['tone']
  chave: ChaveStatus
}

const KOMMO_BADGE: Record<KommoStatus, EstiloBadge> = {
  ok: { tone: 'success', chave: 'status.connected' },
  invalid: { tone: 'destructive', chave: 'status.invalidToken' },
  unreachable: { tone: 'warning', chave: 'status.unreachable' },
  not_configured: { tone: 'neutral', chave: 'status.notConfigured' },
}

const WHATSAPP_BADGE: Record<WhatsappStatus, EstiloBadge> = {
  connected: { tone: 'success', chave: 'status.connected' },
  waiting: { tone: 'warning', chave: 'status.waitingScan' },
  disconnected: { tone: 'destructive', chave: 'status.disconnected' },
}

/**
 * Lacuna 24: a UI **esconde** o que o papel não alcança, em vez de oferecer o
 * botão e traduzir o 403 depois. Sem resposta de `/me/permissions` o botão
 * também não aparece — na dúvida, não ofereça a ação destrutiva.
 */
function podeApagar(
  permissoes: PermissionsResponse | undefined,
  accountId: string,
): boolean {
  if (!permissoes) return false
  if (permissoes.is_super_admin) return true

  const entrada = permissoes.accounts.find(
    (conta) => conta.account_id === accountId,
  )
  if (!entrada) return false

  return (
    entrada.role === 'admin' || entrada.permissions.includes('accounts:delete')
  )
}

function ContasPage() {
  const { t } = useTranslation()
  const search = contasRoute.useSearch()
  const navigate = useNavigate({ from: contasRoute.fullPath })

  const contasQuery = useListAccounts()
  const permissoesQuery = useGetMyPermissions()
  const podeConectar = usePodeConectarConta()

  const contas = dados(contasQuery.data)
  const permissoes = dados(permissoesQuery.data)

  const [contaParaApagar, setContaParaApagar] = useState<Account | null>(null)

  const [busca, setBusca] = useBuscaNaUrl(search.q ?? '', (valor) => {
    void navigate({
      search: (anterior) => ({
        ...anterior,
        q: valor === '' ? undefined : valor,
      }),
      replace: true,
    })
  })

  const filtradas = useMemo(() => {
    if (!contas) return []
    const busca = search.q?.toLowerCase() ?? ''

    return contas.filter((conta) => {
      const casaModo = search.modo === 'todos' || conta.mode === search.modo
      if (!casaModo) return false
      if (busca === '') return true
      return (
        conta.name.toLowerCase().includes(busca) ||
        (conta.subdomain?.toLowerCase().includes(busca) ?? false)
      )
    })
  }, [contas, search.q, search.modo])

  const temFiltro = search.q !== undefined || search.modo !== 'todos'

  return (
    <div className="flex flex-col gap-5 p-4 sm:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="text-xl font-semibold tracking-tight">
            {t('pages.contas.title')}
          </h1>
          <p className="text-callout text-muted-foreground">
            {t('pages.contas.subtitle')}
          </p>
        </div>

        {podeConectar ? (
          <Button asChild size="sm">
            <Link to="/contas/conectar" search={{ modo: 'kommo', passo: 1 }}>
              <Plus aria-hidden />
              {t('pages.contas.connect')}
            </Link>
          </Button>
        ) : null}
      </div>

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
        <Input
          value={busca}
          placeholder={t('pages.contas.searchPlaceholder')}
          aria-label={t('pages.contas.searchLabel')}
          className="w-full sm:max-w-xs"
          onChange={(evento) => setBusca(evento.target.value)}
        />

        <Select
          value={search.modo}
          onValueChange={(valor) => {
            void navigate({
              search: (anterior) => ({
                ...anterior,
                modo: valor as typeof search.modo,
              }),
              replace: true,
            })
          }}
        >
          <SelectTrigger
            className="w-full sm:w-48"
            aria-label={t('pages.contas.modeLabel')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="todos">{t('pages.contas.modeAll')}</SelectItem>
            <SelectItem value="kommo">{t('pages.contas.modeKommo')}</SelectItem>
            <SelectItem value="solo">{t('pages.contas.modeSolo')}</SelectItem>
          </SelectContent>
        </Select>

        {contas ? (
          <span className="text-callout text-muted-foreground sm:ml-auto">
            {temFiltro
              ? t('pages.contas.totalFiltered', {
                  count: filtradas.length,
                  total: contas.length,
                })
              : t('pages.contas.total', { count: contas.length })}
          </span>
        ) : null}
      </div>

      {contasQuery.isPending ? <SkeletonTable rows={6} /> : null}

      {contasQuery.isError ? (
        <EmptyState
          title={t('pages.contas.errorTitle')}
          description={t('pages.contas.errorBody')}
          action={
            <Button size="sm" onClick={() => void contasQuery.refetch()}>
              {t('common.retry')}
            </Button>
          }
        />
      ) : null}

      {contas && contas.length === 0 ? (
        <EmptyState
          icon={Building2}
          title={t('pages.contas.emptyTitle')}
          description={t('pages.contas.emptyBody')}
          action={
            podeConectar ? (
              <Button asChild size="sm">
                <Link to="/contas/conectar" search={{ modo: 'kommo', passo: 1 }}>
                  {t('pages.contas.connect')}
                </Link>
              </Button>
            ) : null
          }
        />
      ) : null}

      {contas && contas.length > 0 && filtradas.length === 0 ? (
        <EmptyState
          title={t('pages.contas.noResultsTitle')}
          description={t('pages.contas.noResultsBody')}
          action={
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                void navigate({
                  search: () => ({ modo: 'todos' as const }),
                  replace: true,
                })
              }}
            >
              {t('common.clear')}
            </Button>
          }
        />
      ) : null}

      {filtradas.length > 0 ? (
        <Card className="overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('pages.contas.columnAccount')}</TableHead>
                <TableHead>{t('pages.contas.columnKommo')}</TableHead>
                <TableHead className="hidden sm:table-cell">
                  {t('pages.contas.columnWhatsapp')}
                </TableHead>
                <TableHead className="hidden sm:table-cell">
                  {t('pages.contas.columnAgent')}
                </TableHead>
                <TableHead className="hidden text-right md:table-cell">
                  {t('pages.contas.columnConversations')}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t('pages.contas.columnLastSync')}
                </TableHead>
                <TableHead className="w-10">
                  <span className="sr-only">
                    {t('pages.contas.columnActions')}
                  </span>
                </TableHead>
              </TableRow>
            </TableHeader>

            <TableBody>
              {filtradas.map((conta) => (
                <LinhaConta
                  key={conta.id}
                  conta={conta}
                  podeApagar={podeApagar(permissoes, conta.id)}
                  onApagar={() => setContaParaApagar(conta)}
                />
              ))}
            </TableBody>
          </Table>
        </Card>
      ) : null}

      {/*
        A `key` remonta o diálogo a cada conta escolhida: o texto digitado na
        confirmação anterior não pode sobreviver para a próxima conta.
      */}
      <DialogoApagarConta
        key={contaParaApagar?.id ?? 'nenhuma'}
        conta={contaParaApagar}
        onOpenChange={(aberto) => {
          if (!aberto) setContaParaApagar(null)
        }}
      />
    </div>
  )
}

interface LinhaContaProps {
  conta: Account
  podeApagar: boolean
  onApagar: () => void
}

function LinhaConta({ conta, podeApagar, onApagar }: LinhaContaProps) {
  const { t } = useTranslation()

  const kommo = KOMMO_BADGE[conta.kommo_status]
  const whatsapp = conta.whatsapp_status
    ? WHATSAPP_BADGE[conta.whatsapp_status]
    : null
  const ultimaSync = formatarRelativo(conta.last_sync_at)

  return (
    <TableRow>
      <TableCell>
        <div className="flex items-center gap-2.5">
          <span
            aria-hidden
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-caption font-bold text-white"
            /* A cor vem do servidor por conta; não há token de tema para ela. */
            style={{ backgroundColor: conta.color ?? 'hsl(var(--primary))' }}
          >
            {conta.initials ?? initials(conta.name)}
          </span>
          <div className="flex min-w-0 flex-col">
            <span className="truncate font-semibold">{conta.name}</span>
            <span className="truncate text-caption text-muted-foreground">
              {conta.subdomain ?? t('pages.contas.modeSolo')}
            </span>
          </div>
        </div>
      </TableCell>

      <TableCell>
        <Badge tone={kommo.tone} dot>
          {t(kommo.chave)}
        </Badge>
      </TableCell>

      <TableCell className="hidden sm:table-cell">
        {whatsapp ? (
          <Badge tone={whatsapp.tone} dot>
            {t(whatsapp.chave)}
          </Badge>
        ) : (
          <TracoAusente motivo={t('status.notConfigured')} />
        )}
      </TableCell>

      <TableCell className="hidden sm:table-cell">
        <Badge tone={conta.agent_active ? 'ai' : 'neutral'} dot>
          {conta.agent_active
            ? t('pages.contas.agentOn')
            : t('pages.contas.agentOff')}
        </Badge>
      </TableCell>

      <TableCell className="hidden text-right tabular-nums md:table-cell">
        {conta.conversations_count ?? 0}
      </TableCell>

      <TableCell className="hidden whitespace-nowrap text-muted-foreground md:table-cell">
        {ultimaSync ?? (
          <TracoAusente
            motivo={
              conta.mode === 'solo'
                ? t('pages.contas.soloNoSync')
                : t('pages.contas.neverSynced')
            }
          />
        )}
      </TableCell>

      <TableCell>
        {podeApagar ? (
          <Button
            variant="ghost"
            size="icon"
            className="text-muted-foreground hover:text-destructive"
            onClick={onApagar}
          >
            <Trash2 aria-hidden />
            <span className="sr-only">
              {t('pages.contas.deleteFor', { name: conta.name })}
            </span>
          </Button>
        ) : null}
      </TableCell>
    </TableRow>
  )
}

/**
 * Traço de dado ausente.
 *
 * O `motivo` não é enfeite: um traço mudo é exatamente o que a v1 mostrava
 * (lacuna 05). Aqui ele vem com a explicação — visível no `title`, lida pelo
 * leitor de tela — para que "vazio" seja um fato, e não um mistério.
 */
function TracoAusente({ motivo }: { motivo: string }) {
  return (
    <span title={motivo} className="text-muted-foreground">
      <span aria-hidden>—</span>
      <span className="sr-only">{motivo}</span>
    </span>
  )
}

/**
 * Wizard de conexão (§2.1). O passo e o modo ficam na URL: recarregar no meio
 * do wizard não joga o operador de volta para a primeira tela.
 */
export const conectarRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/contas/conectar',
  validateSearch: conectarSearchSchema,
  component: ConectarPage,
})

function ConectarPage() {
  const search = conectarRoute.useSearch()
  return <WizardConectar modo={search.modo} passo={search.passo} />
}
