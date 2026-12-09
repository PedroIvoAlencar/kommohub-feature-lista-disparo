import { type ReactNode, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { keepPreviousData, useMutation, useQueryClient } from '@tanstack/react-query'

import {
  getGetSalesMachineConfigQueryKey,
  getGetSalesMachineMetricsQueryKey,
  setSalesMachineStageMap,
  useGetSalesMachineConfig,
  useGetSalesMachineMetrics,
} from '@/api/gen/endpoints/sales-machine/sales-machine'
import { ConversationChannel, SalesMachineRole } from '@/api/gen/model'
import type {
  SalesMachineConfig,
  SalesMachineFirstResponse,
  SalesMachineFunnelStep,
  SalesMachineMetrics,
  SalesMachineResponder,
  SalesMachineStage,
} from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import type { PropsDoDetalhe } from '@/components/integracoes/registro'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { PeriodToggle } from '@/components/ui/period-toggle'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Stat } from '@/components/ui/stat'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useToast } from '@/components/ui/toast'
import { DEFAULT_LOCALE } from '@/i18n'
import { chaveDoDia, formatarDiaLongo, formatarEspera, intervaloDoPeriodo } from '@/lib/date'
import { formatarBRL } from '@/lib/money'
import { formatarPercentual } from '@/lib/numero'
import { cn } from '@/lib/utils'
import { useContaAtual } from '@/lib/use-conta-atual'
import { ABAS_DA_INTEGRACAO, type FiltrosDoPainel } from '@/routes/search'

/**
 * A Máquina de Vendas: o funil da conta medido a partir do histórico de etapa.
 * O painel responde "quanto do que entra vira venda, onde vaza e quanto o lead
 * espera"; as etapas dizem ao painel o que cada etapa do CRM significa — sem
 * isso, "ganho" seria um palpite pelo nome.
 */
export function SecaoMaquinaDeVendas({ accountId, aba, onAba, filtros = {}, onFiltros = () => {} }: PropsDoDetalhe) {
  const { t } = useTranslation()
  const configQuery = useGetSalesMachineConfig(accountId)
  const config = dados(configQuery.data)
  const abaAberta = aba === 'etapas' ? 'etapas' : 'painel'

  return (
    <Tabs
      value={abaAberta}
      onValueChange={(v) => {
        const proxima = ABAS_DA_INTEGRACAO.find((a) => a === v)
        if (proxima) onAba(proxima)
      }}
    >
      <TabsList>
        <TabsTrigger value="painel">{t('pages.maquina.abas.painel')}</TabsTrigger>
        <TabsTrigger value="etapas" className="gap-1.5">
          {t('pages.maquina.abas.etapas')}
          {config && config.unmapped_stages > 0 ? <Badge tone="warning">{config.unmapped_stages}</Badge> : null}
        </TabsTrigger>
      </TabsList>

      <TabsContent value="painel" className="flex flex-col gap-4">
        <PainelDaMaquina
          accountId={accountId}
          config={config}
          filtros={filtros}
          onFiltros={onFiltros}
          onMapear={() => onAba('etapas')}
        />
      </TabsContent>
      <TabsContent value="etapas" className="flex flex-col gap-4">
        {configQuery.isError ? (
          <Aviso tom="erro">{mensagemDoErro(configQuery.error) ?? t('pages.maquina.erro')}</Aviso>
        ) : config ? (
          <MapaDeEtapas key={assinaturaDoMapa(config)} accountId={accountId} config={config} />
        ) : (
          <Skeleton className="h-48 w-full" />
        )}
      </TabsContent>
    </Tabs>
  )
}

/** Valor do Select para "todos" — o Radix não aceita string vazia. */
const TODOS = '__todos__'

const CANAIS = Object.values(ConversationChannel)

function PainelDaMaquina({
  accountId,
  config,
  filtros,
  onFiltros,
  onMapear,
}: {
  accountId: string
  config: SalesMachineConfig | undefined
  filtros: FiltrosDoPainel
  onFiltros: (f: FiltrosDoPainel) => void
  onMapear: () => void
}) {
  const { t } = useTranslation()
  const periodo = filtros.periodo ?? '30d'
  const intervalo = intervaloDoPeriodo(periodo)
  const consulta = useGetSalesMachineMetrics(
    accountId,
    { ...intervalo, pipeline_id: filtros.funil, channel: filtros.canal },
    // Trocar o filtro mantém os números anteriores na tela até os novos chegarem.
    { query: { placeholderData: keepPreviousData } },
  )
  const m = dados(consulta.data)
  const funis = useMemo(() => funisDoMapa(config?.stage_map ?? []), [config])

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <PeriodToggle value={periodo} onChange={(p) => onFiltros({ ...filtros, periodo: p })} />
        <Select
          value={filtros.funil ?? TODOS}
          onValueChange={(v) => onFiltros({ ...filtros, funil: v === TODOS ? undefined : v })}
        >
          <SelectTrigger className="w-auto min-w-40" aria-label={t('pages.maquina.filtros.funil')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={TODOS}>{t('pages.maquina.filtros.todosOsFunis')}</SelectItem>
            {funis.map((f) => (
              <SelectItem key={f.id} value={f.id}>
                {f.nome}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={filtros.canal ?? TODOS}
          onValueChange={(v) => onFiltros({ ...filtros, canal: CANAIS.find((c) => c === v) })}
        >
          <SelectTrigger className="w-auto min-w-40" aria-label={t('pages.maquina.filtros.canal')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={TODOS}>{t('pages.maquina.filtros.todosOsCanais')}</SelectItem>
            {CANAIS.map((c) => (
              <SelectItem key={c} value={c}>
                {t(`pages.conversas.canal.${c}`)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {consulta.isError ? (
        <Aviso tom="erro">{mensagemDoErro(consulta.error) ?? t('pages.maquina.erro')}</Aviso>
      ) : null}
      {m ? <AvisosDoPainel m={m} onMapear={onMapear} /> : null}

      <Kpis m={m} carregando={consulta.isPending} />

      <div className="grid gap-3 lg:grid-cols-5">
        <Card className="flex flex-col gap-3 p-4 lg:col-span-3">
          <Cabecalho titulo={t('pages.maquina.funil.titulo')} ajuda={t('pages.maquina.funil.ajuda')} />
          {m ? <Funil m={m} /> : <Skeleton className="h-40 w-full" />}
        </Card>
        <Card className="flex flex-col gap-3 p-4 lg:col-span-2">
          <Cabecalho titulo={t('pages.maquina.resposta.titulo')} ajuda={t('pages.maquina.resposta.ajuda')} />
          {m ? <PrimeiraResposta r={m.first_response} /> : <Skeleton className="h-40 w-full" />}
        </Card>
      </div>
    </>
  )
}

/**
 * O que o painel precisa dizer antes dos números: desde quando há histórico
 * (antes disso o lead conta onde está, não por onde passou) e as etapas sem
 * papel, cujos leads não avançam no funil.
 */
function AvisosDoPainel({ m, onMapear }: { m: SalesMachineMetrics; onMapear: () => void }) {
  const { t } = useTranslation()
  const desde = m.measuring_since
  const comecouNoPeriodo = desde !== undefined && chaveDoDia(desde) > m.period.from

  return (
    <>
      {desde === undefined ? (
        <Aviso>{t('pages.maquina.aindaSemMedicao')}</Aviso>
      ) : comecouNoPeriodo ? (
        <Aviso>{t('pages.maquina.medindoDesde', { data: formatarDiaLongo(desde) ?? '' })}</Aviso>
      ) : null}
      {m.unmapped_stages > 0 ? (
        <Aviso tom="atencao">
          <span>{t('pages.maquina.semPapel', { count: m.unmapped_stages })}</span>
          <Button variant="link" size="sm" className="h-auto px-0" onClick={onMapear}>
            {t('pages.maquina.mapear')}
          </Button>
        </Aviso>
      ) : null}
    </>
  )
}

function Kpis({ m, carregando }: { m: SalesMachineMetrics | undefined; carregando: boolean }) {
  const { t } = useTranslation()
  const novos = m?.funnel[0]?.reached ?? 0
  const ganhos = m?.funnel.at(-1)
  const won = m?.won
  const r = m?.first_response

  let ajudaDaReceita: string | undefined
  if (won) {
    if (won.count === 0) ajudaDaReceita = t('pages.maquina.kpi.semVendas')
    else if (won.without_value === won.count) ajudaDaReceita = t('pages.maquina.kpi.nenhumValor', { count: won.count })
    else if (won.without_value > 0) ajudaDaReceita = t('pages.maquina.kpi.semValor', { count: won.without_value })
    else ajudaDaReceita = t('pages.maquina.kpi.vendas', { count: won.count })
  }

  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      <Stat
        label={t('pages.maquina.kpi.novos')}
        value={novos}
        hint={t('pages.maquina.kpi.novosAjuda')}
        loading={carregando}
      />
      <Stat
        label={t('pages.maquina.kpi.conversao')}
        value={formatarPercentual(ganhos?.rate_from_total) ?? '—'}
        hint={m ? t('pages.maquina.kpi.conversaoAjuda', { ganhos: ganhos?.reached ?? 0, novos }) : undefined}
        loading={carregando}
      />
      <Stat
        label={t('pages.maquina.kpi.receita')}
        value={won && won.value_cents > 0 ? formatarBRL(won.value_cents) : '—'}
        hint={ajudaDaReceita}
        loading={carregando}
      />
      <Stat
        label={t('pages.maquina.kpi.resposta')}
        value={formatarEspera(r?.median_seconds) ?? '—'}
        hint={
          r === undefined
            ? undefined
            : r.within_5min_rate === undefined
              ? t('pages.maquina.kpi.respostaSemDados')
              : t('pages.maquina.kpi.respostaAjuda', { pct: formatarPercentual(r.within_5min_rate) ?? '' })
        }
        tone={r?.median_seconds !== undefined && r.median_seconds > 300 ? 'warning' : 'default'}
        loading={carregando}
      />
    </div>
  )
}

function Funil({ m }: { m: SalesMachineMetrics }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col gap-3">
      <ol className="flex flex-col gap-2.5">
        {m.funnel.map((d) => (
          <DegrauDoFunil key={d.role} degrau={d} />
        ))}
      </ol>
      <dl className="grid gap-x-4 gap-y-1 border-t pt-3 text-callout sm:grid-cols-2">
        <div className="flex justify-between gap-2">
          <dt className="text-muted-foreground">{t('pages.maquina.funil.perdidos')}</dt>
          <dd className="font-medium tabular-nums">{m.lost}</dd>
        </div>
        <div className="flex justify-between gap-2">
          <dt className="text-muted-foreground">{t('pages.maquina.funil.tempoAteGanhar')}</dt>
          <dd className="font-medium tabular-nums">
            {m.won.median_days_to_win === undefined ? '—' : formatarEspera(m.won.median_days_to_win * 86400)}
          </dd>
        </div>
      </dl>
    </div>
  )
}

function DegrauDoFunil({ degrau }: { degrau: SalesMachineFunnelStep }) {
  const { t } = useTranslation()
  // Um degrau com alguém nunca some da barra: 1 lead em 900 ainda aparece.
  const largura = degrau.reached > 0 ? Math.max(degrau.rate_from_total * 100, 1.5) : 0
  return (
    <li className="flex flex-col gap-1">
      <div className="flex items-baseline justify-between gap-2 text-callout">
        <span className="font-medium">{t(`pages.maquina.papeis.${degrau.role}`)}</span>
        <span className="tabular-nums text-muted-foreground">
          <span className="font-medium text-foreground">{degrau.reached}</span>
          {' · '}
          {formatarPercentual(degrau.rate_from_total)}
          {degrau.rate_from_previous !== undefined ? (
            <> · {t('pages.maquina.funil.doAnterior', { pct: formatarPercentual(degrau.rate_from_previous) ?? '' })}</>
          ) : null}
        </span>
      </div>
      <div className="h-2 rounded-full bg-muted" aria-hidden>
        <div className="h-2 rounded-full bg-primary" style={{ width: `${largura}%` }} />
      </div>
    </li>
  )
}

function PrimeiraResposta({ r }: { r: SalesMachineFirstResponse }) {
  const { t } = useTranslation()
  const quemRespondeu = (quem: SalesMachineResponder) =>
    quem.count === 0
      ? '0'
      : t('pages.maquina.resposta.contagem', { count: quem.count, tempo: formatarEspera(quem.median_seconds) ?? '—' })
  const linhas: { rotulo: string; valor: string; tom?: 'atencao' }[] = [
    { rotulo: t('pages.maquina.resposta.conversas'), valor: String(r.conversations) },
    {
      rotulo: t('pages.maquina.resposta.semResposta'),
      valor: String(r.unanswered),
      tom: r.unanswered > 0 ? 'atencao' : undefined,
    },
    { rotulo: t('pages.maquina.resposta.pelaIa'), valor: quemRespondeu(r.by.ai) },
    { rotulo: t('pages.maquina.resposta.pelaEquipe'), valor: quemRespondeu(r.by.team) },
    { rotulo: t('pages.maquina.resposta.p90'), valor: formatarEspera(r.p90_seconds) ?? '—' },
  ]
  return (
    <dl className="flex flex-col gap-2 text-callout">
      {linhas.map((l) => (
        <div key={l.rotulo} className="flex justify-between gap-3">
          <dt className="text-muted-foreground">{l.rotulo}</dt>
          <dd className={cn('font-medium tabular-nums', l.tom === 'atencao' && 'text-warning')}>
            {l.valor}
          </dd>
        </div>
      ))}
    </dl>
  )
}

// ---------------------------------------------------------------- etapas

const PAPEIS = Object.values(SalesMachineRole)

/** Valor do Select para "sem papel". */
const SEM_PAPEL = '__sem_papel__'

/** Muda quando o servidor devolve outro mapa: o rascunho recomeça dele. */
function assinaturaDoMapa(config: SalesMachineConfig): string {
  return config.stage_map.map((e) => `${e.stage_id}:${e.role ?? ''}:${e.suggested ? 1 : 0}`).join('|')
}

function funisDoMapa(etapas: SalesMachineStage[]): { id: string; nome: string; etapas: SalesMachineStage[] }[] {
  const funis: { id: string; nome: string; etapas: SalesMachineStage[] }[] = []
  for (const e of etapas) {
    let f = funis.find((x) => x.id === e.pipeline_id)
    if (!f) {
      f = { id: e.pipeline_id, nome: e.pipeline, etapas: [] }
      funis.push(f)
    }
    f.etapas.push(e)
  }
  return funis
}

function MapaDeEtapas({ accountId, config }: { accountId: string; config: SalesMachineConfig }) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const ehAdmin = useContaAtual()?.role === 'admin'
  // Só o que a pessoa mudou; o resto é o que o servidor tem.
  const [mudancas, setMudancas] = useState<Record<string, SalesMachineRole | null>>({})
  const [erro, setErro] = useState<string | undefined>()
  const funis = useMemo(() => funisDoMapa(config.stage_map), [config])

  const papelDe = (e: SalesMachineStage): SalesMachineRole | null =>
    e.stage_id in mudancas ? (mudancas[e.stage_id] ?? null) : (e.role ?? null)
  const mudou = Object.keys(mudancas).length > 0

  const salvar = useMutation({
    mutationFn: async () =>
      dados(
        await setSalesMachineStageMap(accountId, {
          stage_map: config.stage_map.flatMap((e) => {
            const role = papelDe(e)
            return role ? [{ stage_id: e.stage_id, role }] : []
          }),
        }),
      ),
    onSuccess: (novo) => {
      setErro(undefined)
      if (novo) queryClient.setQueryData(getGetSalesMachineConfigQueryKey(accountId), novo)
      void queryClient.invalidateQueries({ queryKey: getGetSalesMachineConfigQueryKey(accountId) })
      void queryClient.invalidateQueries({ queryKey: getGetSalesMachineMetricsQueryKey(accountId) })
      toast({ title: t('pages.maquina.etapas.salvo'), tone: 'success' })
    },
    // O 422 diz qual funil ficou sem ganho: a mensagem fica na tela, junto
    // das etapas, e não num toast que some antes de a pessoa achar o funil.
    onError: (e) => setErro(mensagemDoErro(e) ?? t('pages.maquina.etapas.erro')),
  })

  if (config.stage_map.length === 0) {
    return <Aviso>{t('pages.maquina.etapas.semFunis')}</Aviso>
  }

  return (
    <>
      <p className="text-callout text-muted-foreground">{t('pages.maquina.etapas.descricao')}</p>
      {!mudou && config.pipelines_without_won.length > 0 ? (
        <Aviso tom="atencao">
          {t('pages.maquina.etapas.semGanho', {
            funis: new Intl.ListFormat(DEFAULT_LOCALE, { type: 'conjunction' }).format(config.pipelines_without_won),
            count: config.pipelines_without_won.length,
          })}
        </Aviso>
      ) : null}
      {!ehAdmin ? <Aviso>{t('pages.maquina.etapas.soAdmin')}</Aviso> : null}

      <div className="flex flex-col gap-4">
        {funis.map((f) => (
          <section key={f.id} className="flex flex-col gap-1.5" aria-label={f.nome}>
            <h3 className="text-callout font-semibold">{f.nome}</h3>
            <ul className="flex flex-col divide-y rounded-md border">
              {f.etapas.map((e) => {
                const papel = papelDe(e)
                const sugerido = e.suggested && !(e.stage_id in mudancas)
                return (
                  <li key={e.stage_id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                    <span className="flex items-center gap-2 text-callout">
                      {e.stage}
                      {sugerido ? (
                        <Badge tone="ai" title={t('pages.maquina.etapas.sugeridoAjuda')}>
                          {t('pages.maquina.etapas.sugerido')}
                        </Badge>
                      ) : null}
                    </span>
                    <Select
                      value={papel ?? SEM_PAPEL}
                      disabled={!ehAdmin || salvar.isPending}
                      onValueChange={(v) => {
                        const novo = PAPEIS.find((p) => p === v) ?? null
                        setMudancas((atual) => ({ ...atual, [e.stage_id]: novo }))
                      }}
                    >
                      <SelectTrigger className="w-44" aria-label={t('pages.maquina.etapas.papelDe', { etapa: e.stage })}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={SEM_PAPEL}>{t('pages.maquina.etapas.semPapel')}</SelectItem>
                        {PAPEIS.map((p) => (
                          <SelectItem key={p} value={p}>
                            {t(`pages.maquina.papeis.${p}`)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </li>
                )
              })}
            </ul>
          </section>
        ))}
      </div>

      {erro ? <Aviso tom="erro">{erro}</Aviso> : null}
      {ehAdmin ? (
        <div className="flex flex-wrap gap-2">
          {/* Salvar com o palpite intacto também vale: é a pessoa confirmando. */}
          <Button onClick={() => salvar.mutate()} disabled={salvar.isPending}>
            {salvar.isPending ? t('pages.maquina.etapas.salvando') : t('pages.maquina.etapas.salvar')}
          </Button>
          {mudou ? (
            <Button
              variant="ghost"
              disabled={salvar.isPending}
              onClick={() => {
                setMudancas({})
                setErro(undefined)
              }}
            >
              {t('pages.maquina.etapas.descartar')}
            </Button>
          ) : null}
        </div>
      ) : null}
    </>
  )
}

// ---------------------------------------------------------------- miúdos

function Cabecalho({ titulo, ajuda }: { titulo: string; ajuda: string }) {
  return (
    <div className="flex flex-col gap-0.5">
      <h3 className="text-body font-semibold">{titulo}</h3>
      <p className="text-caption text-muted-foreground">{ajuda}</p>
    </div>
  )
}

function Aviso({ tom = 'info', children }: { tom?: 'info' | 'atencao' | 'erro'; children: ReactNode }) {
  const classes = {
    info: 'border-border text-muted-foreground',
    atencao: 'border-warning/40 text-foreground',
    erro: 'border-destructive/40 text-destructive',
  }
  return (
    <div
      role={tom === 'erro' ? 'alert' : 'status'}
      className={cn('flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border px-3 py-2 text-callout', classes[tom])}
    >
      {children}
    </div>
  )
}
