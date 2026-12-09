import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { AlertTriangle, Flame } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import {
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip as ChartTooltip,
  XAxis,
  YAxis,
} from 'recharts'

import { useGetOverview } from '@/api/gen/endpoints/dashboard/dashboard'
import type { HotLead, OverviewAlert, OverviewPoint } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { EmptyState } from '@/components/ui/empty-state'
import { PeriodToggle, periodEmDias } from '@/components/ui/period-toggle'
import { SkeletonTable } from '@/components/ui/skeleton'
import { Stat } from '@/components/ui/stat'
import { formatarRelativo } from '@/lib/date'
import { formatarBRL } from '@/lib/money'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { panelRoute } from '@/routes/panel'
import { dashboardSearchSchema } from '@/routes/search'

/** §2 + lacunas 6 e 8: KPIs reais, alertas e custo de IA. */
export const dashboardRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/dashboard',
  validateSearch: dashboardSearchSchema,
  component: DashboardPage,
})

function DashboardPage() {
  const { t } = useTranslation()
  const search = dashboardRoute.useSearch()
  const navigate = useNavigate({ from: dashboardRoute.fullPath })
  const accountId = useResolvedAccountId()

  const query = useGetOverview(
    accountId ?? '',
    { days: periodEmDias(search.periodo) },
    {
      query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
    },
  )
  const overview = dados(query.data)
  const carregando = query.isPending && accountId !== null

  const kpis = useMemo(
    () =>
      [
        {
          label: t('pages.dashboard.kpi.conversations'),
          value: overview?.conversations,
        },
        { label: t('pages.dashboard.kpi.messages'), value: overview?.messages },
        {
          label: t('pages.dashboard.kpi.aiReplies'),
          value: overview?.ai_replies,
        },
        { label: t('pages.dashboard.kpi.handoffs'), value: overview?.handoffs },
        {
          label: t('pages.dashboard.kpi.newLeads'),
          value: overview?.new_leads,
        },
        {
          label: t('pages.dashboard.kpi.summaries'),
          value: overview?.summaries,
        },
        {
          label: t('pages.dashboard.kpi.followupsSent'),
          value: overview?.followups_sent,
        },
        {
          label: t('pages.dashboard.kpi.auditAlerts'),
          value: overview?.audit_alerts,
          tone:
            (overview?.audit_alerts ?? 0) > 0
              ? ('warning' as const)
              : undefined,
        },
        {
          label: t('pages.dashboard.kpi.auditBreaches'),
          value: overview?.audit_breaches,
          tone:
            (overview?.audit_breaches ?? 0) > 0
              ? ('danger' as const)
              : undefined,
        },
      ] as const,
    [overview, t],
  )

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">
            {t('pages.dashboard.title')}
          </h1>
          <p className="text-callout text-muted-foreground">
            {t('pages.dashboard.subtitle')}
          </p>
        </div>
        <PeriodToggle
          value={search.periodo}
          onChange={(periodo) =>
            void navigate({
              search: (prev) => ({ ...prev, periodo }),
              replace: true,
            })
          }
        />
      </div>

      {query.error && !overview ? (
        <EmptyState
          title={t('pages.dashboard.errorTitle')}
          description={t('pages.dashboard.errorBody')}
          action={
            <Button
              size="sm"
              variant="outline"
              onClick={() => void query.refetch()}
            >
              {t('common.retry')}
            </Button>
          }
        />
      ) : (
        <>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            {kpis.map((kpi) => (
              <Stat
                key={kpi.label}
                label={kpi.label}
                value={kpi.value ?? '—'}
                tone={'tone' in kpi ? kpi.tone : undefined}
                loading={carregando}
              />
            ))}
            {/*
              A API ainda devolve cost_cents fixo em 0 (não mede consumo). Mostrar
              "R$ 0,00" ao lado de centenas de respostas da IA seria mentira: sem
              valor medido, o cartão diz que não monitora.
            */}
            <Stat
              label={t('pages.dashboard.kpi.cost')}
              value={
                overview && overview.cost_cents > 0
                  ? (formatarBRL(overview.cost_cents) ?? '—')
                  : '—'
              }
              hint={
                overview &&
                overview.cost_cents > 0 &&
                overview.budget_used_percent !== undefined &&
                overview.budget_cents
                  ? t('pages.dashboard.costBudget', {
                      percent: overview.budget_used_percent,
                      budget: formatarBRL(overview.budget_cents) ?? '—',
                    })
                  : t('pages.dashboard.costUnavailable')
              }
              tone={
                (overview?.budget_used_percent ?? 0) >= 80
                  ? ('warning' as const)
                  : undefined
              }
              loading={carregando}
            />
          </div>

          {/*
            Série e leads quentes existem no contrato, mas a API ainda os manda
            vazios. Um cartão dizendo "sem movimento" ao lado de milhares de
            mensagens seria falso — eles só aparecem quando houver dado.
          */}
          {overview && overview.series.length > 0 ? (
            <SerieDoPeriodo pontos={overview.series} />
          ) : null}

          <div
            className={
              overview && overview.hot_leads.length > 0
                ? 'grid gap-4 lg:grid-cols-2'
                : 'grid gap-4'
            }
          >
            {overview && overview.hot_leads.length > 0 ? (
              <LeadsQuentes leads={overview.hot_leads} />
            ) : null}
            <AlertasRecentes
              alertas={overview?.recent_alerts ?? []}
              carregando={carregando}
            />
          </div>
        </>
      )}
    </div>
  )
}

/**
 * A série que o contrato sempre mandou e a tela ignorava: um ponto por dia.
 * As cores contam a mesma história do resto do painel — mensagens em azul de
 * equipe, respostas da IA em violeta, conversas na tinta.
 */
function SerieDoPeriodo({ pontos }: { pontos: OverviewPoint[] }) {
  const { t } = useTranslation()

  return (
    <Card className="flex flex-col">
      <div className="border-b px-4 py-3">
        <h2 className="text-body font-semibold">
          {t('pages.dashboard.seriesTitle')}
        </h2>
      </div>
      <div className="h-56 p-3">
        <ResponsiveContainer width="100%" height="100%">
          <LineChart
            data={pontos}
            margin={{ top: 4, right: 8, bottom: 0, left: -18 }}
          >
            <CartesianGrid stroke="hsl(var(--border))" vertical={false} />
            <XAxis
              dataKey="label"
              tick={{ fill: 'hsl(var(--muted-foreground))', fontSize: 12 }}
              tickLine={false}
              axisLine={{ stroke: 'hsl(var(--border))' }}
            />
            <YAxis
              allowDecimals={false}
              tick={{ fill: 'hsl(var(--muted-foreground))', fontSize: 12 }}
              tickLine={false}
              axisLine={false}
            />
            <ChartTooltip
              contentStyle={{
                backgroundColor: 'hsl(var(--popover))',
                border: '1px solid hsl(var(--border))',
                borderRadius: 8,
                color: 'hsl(var(--foreground))',
                fontSize: 13,
              }}
            />
            <Line
              type="monotone"
              dataKey="messages"
              name={t('pages.dashboard.serieMensagens')}
              stroke="hsl(var(--equipe))"
              strokeWidth={2}
              dot={false}
            />
            <Line
              type="monotone"
              dataKey="ai_replies"
              name={t('pages.dashboard.serieRespostasIa')}
              stroke="hsl(var(--ai))"
              strokeWidth={2}
              dot={false}
            />
            <Line
              type="monotone"
              dataKey="conversations"
              name={t('pages.dashboard.serieConversas')}
              stroke="hsl(var(--foreground))"
              strokeWidth={2}
              dot={false}
            />
          </LineChart>
        </ResponsiveContainer>
      </div>
    </Card>
  )
}

/** Lacuna 6 irmã: o contrato manda os leads quentes e a conversa de cada um. */
function LeadsQuentes({ leads }: { leads: HotLead[] }) {
  const { t } = useTranslation()

  return (
    <Card className="flex flex-col">
      <div className="border-b px-4 py-3">
        <h2 className="text-body font-semibold">
          {t('pages.dashboard.hotLeadsTitle')}
        </h2>
      </div>
      <ul className="divide-y">
        {leads.map((lead) => (
          <li key={lead.conversation_id}>
            <Link
              to="/conversas"
              search={{ conversa: lead.conversation_id }}
              className="flex items-start gap-3 px-4 py-3 hover:bg-muted/50"
            >
              <Flame
                aria-hidden
                className="mt-0.5 size-4 shrink-0 text-warning"
              />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-callout font-medium">
                  {lead.name}
                </span>
                {lead.reason ? (
                  <span className="block truncate text-caption text-muted-foreground">
                    {lead.reason}
                  </span>
                ) : null}
                {lead.stage_label ? (
                  <span className="block truncate text-caption text-muted-foreground">
                    {lead.stage_label}
                  </span>
                ) : null}
              </span>
              <span className="shrink-0 text-caption tabular-nums text-muted-foreground">
                {t('pages.dashboard.hotLeadScore', { score: lead.score })}
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  )
}

function AlertasRecentes({
  alertas,
  carregando,
}: {
  alertas: OverviewAlert[]
  carregando: boolean
}) {
  const { t } = useTranslation()

  return (
    <Card className="flex flex-col">
      <div className="border-b px-4 py-3">
        <h2 className="text-body font-semibold">
          {t('pages.dashboard.alertsTitle')}
        </h2>
      </div>
      {carregando ? (
        <div className="p-4">
          <SkeletonTable rows={4} />
        </div>
      ) : alertas.length === 0 ? (
        <div className="px-4 py-8">
          <EmptyState
            title={t('pages.dashboard.alertsEmptyTitle')}
            description={t('pages.dashboard.alertsEmptyBody')}
          />
        </div>
      ) : (
        <ul className="divide-y">
          {alertas.map((a) => {
            const conteudo = (
              <div className="flex items-start gap-3 px-4 py-3">
                <AlertTriangle
                  className={
                    a.level === 'erro'
                      ? 'mt-0.5 size-4 shrink-0 text-destructive'
                      : 'mt-0.5 size-4 shrink-0 text-warning'
                  }
                />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-callout font-medium">
                    {a.title}
                  </div>
                  {a.body ? (
                    <div className="truncate text-caption text-muted-foreground">
                      {a.body}
                    </div>
                  ) : null}
                </div>
                <span className="shrink-0 text-caption text-muted-foreground">
                  {formatarRelativo(a.created_at) ?? ''}
                </span>
              </div>
            )
            return (
              <li key={a.id}>
                {a.conversation_id ? (
                  <Link
                    to="/conversas"
                    search={{ conversa: a.conversation_id }}
                    className="block hover:bg-muted/50"
                  >
                    {conteudo}
                  </Link>
                ) : (
                  conteudo
                )}
              </li>
            )
          })}
        </ul>
      )}
    </Card>
  )
}
