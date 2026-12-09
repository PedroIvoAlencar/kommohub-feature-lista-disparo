import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { CheckCheck } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getListNotificationPrefsQueryKey,
  getListNotificationsQueryKey,
  markAllNotificationsRead,
  markNotificationRead,
  setNotificationPref,
  useListNotificationPrefs,
  useListNotifications,
} from '@/api/gen/endpoints/notifications/notifications'
import {
  NotificationCategory,
  NotificationChannel,
  NotificationEvent,
  type Notification,
  type NotificationLevel,
  type NotificationPref,
} from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { EmptyState } from '@/components/ui/empty-state'
import { EstadoDaConsulta } from '@/components/ui/estado-da-consulta'
import { SkeletonTable } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { panelRoute } from '@/routes/panel'
import { notificacoesSearchSchema } from '@/routes/search'

/** §2.10 — central + matriz de preferências (6 eventos × 3 canais). */
export const notificacoesRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/notificacoes',
  validateSearch: notificacoesSearchSchema,
  component: NotificacoesPage,
})

/** Filtro da URL → categoria do contrato. `todas` = sem filtro. */
const CATEGORIA_API: Record<string, NotificationCategory | undefined> = {
  todas: undefined,
  erros: NotificationCategory.erro,
  handoff: NotificationCategory.handoff,
  leads_quentes: NotificationCategory.lead,
  sistema: NotificationCategory.sistema,
}

const TOM_POR_NIVEL: Record<NotificationLevel, 'neutral' | 'success' | 'warning' | 'destructive'> = {
  info: 'neutral',
  sucesso: 'success',
  alerta: 'warning',
  erro: 'destructive',
}

function NotificacoesPage() {
  const { t } = useTranslation()
  const search = notificacoesRoute.useSearch()
  const navigate = useNavigate({ from: notificacoesRoute.fullPath })

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">{t('pages.notificacoes.title')}</h1>
        <p className="text-callout text-muted-foreground">{t('pages.notificacoes.subtitle')}</p>
      </div>

      <Tabs
        value={search.tab}
        onValueChange={(tab) =>
          void navigate({
            search: (prev) => ({ ...prev, tab: tab as typeof search.tab }),
            replace: true,
          })
        }
      >
        <TabsList>
          <TabsTrigger value="central">{t('pages.notificacoes.tabCentral')}</TabsTrigger>
          <TabsTrigger value="preferencias">
            {t('pages.notificacoes.tabPrefs')}
          </TabsTrigger>
        </TabsList>

        <TabsContent value="central">
          <AbaCentral />
        </TabsContent>
        <TabsContent value="preferencias">
          <AbaPreferencias />
        </TabsContent>
      </Tabs>
    </div>
  )
}

/* ── Central ────────────────────────────────────────────────────────────── */

function AbaCentral() {
  const { t } = useTranslation()
  const search = notificacoesRoute.useSearch()
  const navigate = useNavigate({ from: notificacoesRoute.fullPath })
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const categoria = CATEGORIA_API[search.categoria]
  const params = useMemo(
    () => (categoria ? { category: categoria } : {}),
    [categoria],
  )

  const query = useListNotifications(accountId ?? '', params, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const pagina = dados(query.data)
  const todos = useMemo(() => pagina?.items ?? [], [pagina])
  const itens = search.apenasNaoLidas ? todos.filter((n) => !n.read) : todos

  const invalidar = () =>
    void queryClient.invalidateQueries({
      queryKey: getListNotificationsQueryKey(accountId ?? ''),
    })

  const marcarUma = useMutation({
    mutationFn: (id: string) => markNotificationRead(accountId ?? '', id),
    onSuccess: invalidar,
    onError: () => toast({ title: t('pages.notificacoes.markError'), tone: 'destructive' }),
  })
  const marcarTodas = useMutation({
    mutationFn: () =>
      markAllNotificationsRead(accountId ?? '', categoria ? { category: categoria } : undefined),
    onSuccess: () => {
      invalidar()
      toast({ title: t('pages.notificacoes.allMarked'), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.notificacoes.markError'), tone: 'destructive' }),
  })

  const categorias = ['todas', 'erros', 'handoff', 'leads_quentes', 'sistema'] as const

  return (
    <div className="mt-4 flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="flex flex-wrap gap-1">
          {categorias.map((c) => (
            <Button
              key={c}
              size="sm"
              variant={search.categoria === c ? 'default' : 'outline'}
              onClick={() =>
                void navigate({ search: (prev) => ({ ...prev, categoria: c }), replace: true })
              }
            >
              {t(`pages.notificacoes.cat.${c}`)}
            </Button>
          ))}
        </div>
        <label className="ml-auto flex items-center gap-2 text-callout">
          <Switch
            checked={search.apenasNaoLidas}
            onCheckedChange={(v) =>
              void navigate({
                search: (prev) => ({ ...prev, apenasNaoLidas: v || undefined }),
                replace: true,
              })
            }
          />
          {t('pages.notificacoes.onlyUnread')}
        </label>
        <Button
          size="sm"
          variant="outline"
          disabled={marcarTodas.isPending || itens.every((n) => n.read)}
          onClick={() => marcarTodas.mutate()}
        >
          <CheckCheck className="size-4" />
          {t('pages.notificacoes.markAll')}
        </Button>
      </div>

      <Card>
        {query.isPending && accountId !== null ? (
          <div className="p-4">
            <SkeletonTable rows={6} />
          </div>
        ) : query.error ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.notificacoes.errorTitle')}
              description={t('pages.notificacoes.errorBody')}
            />
          </div>
        ) : itens.length === 0 ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.notificacoes.emptyTitle')}
              description={t('pages.notificacoes.emptyBody')}
            />
          </div>
        ) : (
          <ul className="divide-y">
            {itens.map((n) => (
              <LinhaNotificacao
                key={n.id}
                notificacao={n}
                aoMarcar={() => marcarUma.mutate(n.id)}
                marcando={marcarUma.isPending}
              />
            ))}
          </ul>
        )}
      </Card>
    </div>
  )
}

function LinhaNotificacao({
  notificacao,
  aoMarcar,
  marcando,
}: {
  notificacao: Notification
  aoMarcar: () => void
  marcando: boolean
}) {
  const { t } = useTranslation()
  return (
    <li className={notificacao.read ? 'flex items-start gap-3 px-4 py-3' : 'flex items-start gap-3 bg-muted/40 px-4 py-3'}>
      <Badge tone={TOM_POR_NIVEL[notificacao.level]} className="mt-0.5 shrink-0">
        {t(`pages.notificacoes.level.${notificacao.level}`)}
      </Badge>
      <div className="min-w-0 flex-1">
        {/* O aviso que aponta uma conversa leva até ela — antes era só texto. */}
        {notificacao.conversation_id ? (
          <Link
            to="/conversas"
            search={{ conversa: notificacao.conversation_id }}
            className="text-callout font-medium underline-offset-2 hover:underline"
          >
            {notificacao.title}
          </Link>
        ) : (
          <div className="text-callout font-medium">{notificacao.title}</div>
        )}
        {notificacao.body ? (
          <div className="text-caption text-muted-foreground">{notificacao.body}</div>
        ) : null}
      </div>
      <span className="shrink-0 text-caption text-muted-foreground">
        {formatarRelativo(notificacao.created_at) ?? ''}
      </span>
      {!notificacao.read ? (
        <Button size="sm" variant="ghost" onClick={aoMarcar} disabled={marcando}>
          {t('pages.notificacoes.markOne')}
        </Button>
      ) : null}
    </li>
  )
}

/* ── Preferências ───────────────────────────────────────────────────────── */

function AbaPreferencias() {
  const { t } = useTranslation()
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const query = useListNotificationPrefs(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })

  const mapa = useMemo(() => {
    const prefs = dados(query.data) ?? []
    const m = new Map<string, NotificationPref>()
    for (const p of prefs) m.set(`${p.event}:${p.channel}`, p)
    return m
  }, [query.data])

  const gravar = useMutation({
    mutationFn: (body: { event: NotificationEvent; channel: NotificationChannel; enabled: boolean }) =>
      setNotificationPref(accountId ?? '', body),
    onSuccess: () =>
      void queryClient.invalidateQueries({
        queryKey: getListNotificationPrefsQueryKey(accountId ?? ''),
      }),
    onError: () => toast({ title: t('pages.notificacoes.prefError'), tone: 'destructive' }),
  })

  const eventos = Object.values(NotificationEvent)
  const canais = Object.values(NotificationChannel)

  return (
    <div className="mt-4">
      {/* Sem preferência gravada a matriz mostra o padrão (tudo ligado), então
          "vazio" não existe aqui — só carregando, erro e conteúdo. */}
      <EstadoDaConsulta
        carregando={query.isPending && accountId !== null}
        erro={query.isError}
        vazio={false}
        aoTentarDeNovo={() => void query.refetch()}
        esqueleto={
          <Card className="p-4">
            <SkeletonTable rows={6} />
          </Card>
        }
        tituloDoVazio={t('pages.notificacoes.emptyTitle')}
      >
        <Card className="overflow-x-auto">
          <table className="w-full text-callout">
            <thead>
              <tr className="border-b text-left text-muted-foreground">
                <th className="px-4 py-3 font-medium">{t('pages.notificacoes.eventCol')}</th>
                {canais.map((c) => (
                  <th key={c} className="px-4 py-3 text-center font-medium">
                    {t(`pages.notificacoes.channel.${c}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y">
              {eventos.map((ev) => (
                <tr key={ev}>
                  <td className="px-4 py-3 font-medium">{t(`pages.notificacoes.event.${ev}`)}</td>
                  {canais.map((ch) => {
                    const pref = mapa.get(`${ev}:${ch}`)
                    const ligado = pref?.enabled ?? true
                    const forcado = pref?.forced ?? false
                    return (
                      <td key={ch} className="px-4 py-3 text-center">
                        <Switch
                          checked={ligado}
                          disabled={forcado || gravar.isPending}
                          onCheckedChange={(v) =>
                            gravar.mutate({ event: ev, channel: ch, enabled: v })
                          }
                          aria-label={`${t(`pages.notificacoes.event.${ev}`)} · ${t(`pages.notificacoes.channel.${ch}`)}`}
                        />
                      </td>
                    )
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      </EstadoDaConsulta>
    </div>
  )
}
