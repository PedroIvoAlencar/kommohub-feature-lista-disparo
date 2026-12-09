import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  addDigestRecipient,
  deleteDigestRecipient,
  getGetDigestConfigQueryKey,
  getListDigestRecipientsQueryKey,
  runDigest,
  setDigestConfig,
  useGetDigestConfig,
  useListDigestRecipients,
} from '@/api/gen/endpoints/digest/digest'
import {
  getGetAuditGuidelinesQueryKey,
  getListSummariesQueryKey,
  reauditSummaries,
  runSummaries,
  setAuditGuidelines,
  useGetAuditGuidelines,
  useListSummaries,
} from '@/api/gen/endpoints/summaries/summaries'
import {
  AuditStatus,
  DigestSection,
  type DigestConfig,
  type DigestRecipient,
  type DigestRunResponse,
  type Sentiment,
  type Summary,
} from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { EstadoDaConsulta } from '@/components/ui/estado-da-consulta'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { PeriodToggle } from '@/components/ui/period-toggle'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton, SkeletonTable } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo, intervaloDoPeriodo } from '@/lib/date'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { useBuscaNaUrl } from '@/lib/use-busca-na-url'
import { panelRoute } from '@/routes/panel'
import { resumosSearchSchema, type ResumosTab } from '@/routes/search'

/** §2.9 — resumo + auditoria contra as diretrizes da conta. */
export const resumosRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/resumos',
  validateSearch: resumosSearchSchema,
  component: ResumosPage,
})

/** Filtro da URL → audit_status do contrato. `todas` = sem filtro. */
const AUDITORIA_API: Record<string, AuditStatus | undefined> = {
  todas: undefined,
  conforme: AuditStatus.ok,
  alerta: AuditStatus.alerta,
  violacao: AuditStatus.violacao,
}

const TOM_AUDITORIA: Record<AuditStatus, 'success' | 'warning' | 'destructive'> = {
  ok: 'success',
  alerta: 'warning',
  violacao: 'destructive',
}

const TOM_SENTIMENTO: Record<Sentiment, 'success' | 'neutral' | 'destructive'> = {
  pos: 'success',
  neu: 'neutral',
  neg: 'destructive',
}

function ResumosPage() {
  const { t } = useTranslation()
  const search = resumosRoute.useSearch()
  const navigate = useNavigate({ from: resumosRoute.fullPath })
  const accountId = useResolvedAccountId()

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">{t('pages.resumos.title')}</h1>
        <p className="text-callout text-muted-foreground">{t('pages.resumos.subtitle')}</p>
      </div>

      <Tabs
        value={search.tab}
        onValueChange={(value) =>
          void navigate({
            search: (prev) => ({ ...prev, tab: value as ResumosTab }),
            replace: true,
          })
        }
      >
        <TabsList>
          <TabsTrigger value="conversas">{t('pages.resumos.tabConversas')}</TabsTrigger>
          <TabsTrigger value="diario">{t('pages.resumos.tabDiario')}</TabsTrigger>
          <TabsTrigger value="diretrizes">{t('pages.resumos.tabDiretrizes')}</TabsTrigger>
        </TabsList>
      </Tabs>

      {search.tab === 'conversas' ? <AbaConversas /> : null}
      {search.tab === 'diario' ? <AbaDiario accountId={accountId} /> : null}
      {search.tab === 'diretrizes' ? <AbaDiretrizes accountId={accountId} /> : null}
    </div>
  )
}

/**
 * GerarDoDia é o pedido explícito: resumo e auditoria das conversas de um dia.
 *
 * Existe porque nada disso acontece mais sozinho — o digest rodava de hora em
 * hora e resumia conversa que ninguém ia ler. Aqui o gestor escolhe o dia e
 * pede; por padrão só completa o que falta, para pedir de novo não duplicar nem
 * pagar IA à toa.
 */
function GerarDoDia({ accountId }: { accountId: string | null }) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [dia, setDia] = useState(() => new Date().toISOString().slice(0, 10))

  const gerar = useMutation({
    mutationFn: () => runSummaries(accountId ?? '', { date: dia, only_missing: true }),
    onSuccess: (resp) => {
      const r = dados(resp)
      void queryClient.invalidateQueries({ queryKey: getListSummariesQueryKey(accountId ?? '') })
      toast({
        title: t('pages.resumos.doDia.pronto', {
          gerados: r?.generated ?? 0,
          pulados: r?.skipped ?? 0,
        }),
        tone: 'success',
      })
    },
    onError: () => toast({ title: t('pages.resumos.doDia.erro'), tone: 'destructive' }),
  })

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Label htmlFor="dia-resumo" className="text-caption text-muted-foreground">
        {t('pages.resumos.doDia.rotulo')}
      </Label>
      <Input
        id="dia-resumo"
        type="date"
        value={dia}
        onChange={(e) => setDia(e.target.value)}
        className="w-40"
      />
      <Button
        size="sm"
        variant="outline"
        disabled={gerar.isPending || accountId === null || dia === ''}
        onClick={() => gerar.mutate()}
      >
        {gerar.isPending ? t('pages.resumos.doDia.gerando') : t('pages.resumos.doDia.gerar')}
      </Button>
    </div>
  )
}

function AbaConversas() {
  const { t } = useTranslation()
  const search = resumosRoute.useSearch()
  const navigate = useNavigate({ from: resumosRoute.fullPath })
  const accountId = useResolvedAccountId()

  const params = useMemo(() => {
    const { from, to } = intervaloDoPeriodo(search.periodo)
    const auditoria = AUDITORIA_API[search.auditoria]
    return { from, to, ...(auditoria ? { audit_status: auditoria } : {}) }
  }, [search.periodo, search.auditoria])

  const query = useListSummaries(accountId ?? '', params, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const pagina = dados(query.data)

  // O contrato não expõe busca textual em resumos; o filtro por rótulo é local.
  const itens = useMemo(() => {
    const todos = pagina?.items ?? []
    const q = search.q?.toLowerCase()
    if (!q) return todos
    return todos.filter(
      (s) =>
        s.lead_label?.toLowerCase().includes(q) || s.intent?.toLowerCase().includes(q),
    )
  }, [pagina, search.q])

  const irPara = (mudanca: Partial<typeof search>) =>
    void navigate({ search: (prev) => ({ ...prev, ...mudanca }), replace: true })

  // A digitação fica no estado local; a URL recebe o valor aparado com atraso.
  // Gravar a cada tecla poluía o histórico e refazia a lista no meio da palavra.
  const [busca, setBusca] = useBuscaNaUrl(search.q ?? '', (valor) =>
    irPara({ q: valor === '' ? undefined : valor }),
  )

  const auditorias = ['todas', 'conforme', 'alerta', 'violacao'] as const

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="flex flex-wrap gap-1">
          {auditorias.map((a) => (
            <Button
              key={a}
              size="sm"
              variant={search.auditoria === a ? 'default' : 'outline'}
              onClick={() => irPara({ auditoria: a })}
            >
              {t(`pages.resumos.audit.${a}`)}
            </Button>
          ))}
        </div>
        <Input
          value={busca}
          onChange={(e) => setBusca(e.target.value)}
          placeholder={t('pages.resumos.searchPlaceholder')}
          className="ml-auto w-full max-w-xs"
        />
        <PeriodToggle value={search.periodo} onChange={(periodo) => irPara({ periodo })} />
      </div>

      <GerarDoDia accountId={accountId} />

      {query.isPending && accountId !== null ? (
        <Card className="p-4">
          <SkeletonTable rows={6} />
        </Card>
      ) : query.error ? (
        <EmptyState title={t('pages.resumos.errorTitle')} description={t('pages.resumos.errorBody')} />
      ) : itens.length === 0 ? (
        <EmptyState title={t('pages.resumos.emptyTitle')} description={t('pages.resumos.emptyBody')} />
      ) : (
        <div className="flex flex-col gap-3">
          {itens.map((s) => (
            <CartaoResumo key={s.id} resumo={s} />
          ))}
        </div>
      )}
    </div>
  )
}

/* ── Diretrizes de auditoria ────────────────────────────────────────────── */

/**
 * A régua da conta: o texto contra o qual a IA audita cada conversa ao gerar o
 * resumo. O backend e o pipeline já a usavam — faltava a tela para escrevê-la.
 */
function AbaDiretrizes({ accountId }: { accountId: string | null }) {
  const query = useGetAuditGuidelines(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const atual = dados(query.data)
  if (!accountId) return null
  // A consulta que falha mostrava esqueleto para sempre; EstadoDaConsulta dá o
  // erro com "Tentar de novo". `vazio` nunca acontece: a config sempre existe.
  return (
    <EstadoDaConsulta
      carregando={query.isPending || (!atual && !query.isError)}
      erro={query.isError}
      vazio={false}
      aoTentarDeNovo={() => void query.refetch()}
      esqueleto={<Skeleton className="h-64 w-full" />}
      tituloDoVazio=""
    >
      {atual ? (
        <PainelDiretrizes
          key={accountId}
          accountId={accountId}
          atual={atual.guidelines}
        />
      ) : null}
    </EstadoDaConsulta>
  )
}

function PainelDiretrizes({ accountId, atual }: { accountId: string; atual: string }) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [texto, setTexto] = useState(atual)
  const [reauditado, setReauditado] = useState<number | null>(null)
  // Reauditar roda IA sobre todos os resumos — gasta créditos, então o clique
  // só abre o diálogo (lacuna 15).
  const [confirmandoReaudit, setConfirmandoReaudit] = useState(false)

  const salvar = useMutation({
    mutationFn: () => setAuditGuidelines(accountId, { guidelines: texto }),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: getGetAuditGuidelinesQueryKey(accountId),
      })
      toast({ title: t('pages.resumos.diretrizes.saved'), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.resumos.diretrizes.saveError'), tone: 'destructive' }),
  })

  const reauditar = useMutation({
    mutationFn: () => reauditSummaries(accountId, {}),
    onSuccess: (resp) => {
      const r = dados(resp)
      setReauditado(r?.reaudited ?? 0)
      setConfirmandoReaudit(false)
      toast({
        title: t('pages.resumos.diretrizes.reauditado', { count: r?.reaudited ?? 0 }),
        tone: 'success',
      })
    },
    onError: () =>
      toast({ title: t('pages.resumos.diretrizes.reauditError'), tone: 'destructive' }),
  })

  return (
    <Card className="flex max-w-3xl flex-col gap-3 p-4">
      <div>
        <div className="text-body font-semibold">{t('pages.resumos.diretrizes.titulo')}</div>
        <p className="text-caption text-muted-foreground">
          {t('pages.resumos.diretrizes.hint')}
        </p>
      </div>
      <Textarea
        rows={10}
        value={texto}
        onChange={(e) => setTexto(e.target.value)}
        placeholder={t('pages.resumos.diretrizes.placeholder')}
        className="font-mono text-callout"
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button disabled={salvar.isPending} onClick={() => salvar.mutate()}>
          {salvar.isPending ? t('common.saving') : t('common.save')}
        </Button>
        <Button
          variant="outline"
          disabled={reauditar.isPending || texto.trim() === ''}
          onClick={() => setConfirmandoReaudit(true)}
        >
          {reauditar.isPending
            ? t('pages.resumos.diretrizes.reauditando')
            : t('pages.resumos.diretrizes.reauditarTudo')}
        </Button>
        {reauditado !== null ? (
          <span className="text-caption text-muted-foreground">
            {t('pages.resumos.diretrizes.reauditado', { count: reauditado })}
          </span>
        ) : null}
      </div>

      <ConfirmDialog
        open={confirmandoReaudit}
        onOpenChange={setConfirmandoReaudit}
        title={t('pages.resumos.diretrizes.reauditarTitulo')}
        description={t('pages.resumos.diretrizes.reauditarCorpo')}
        confirmLabel={t('pages.resumos.diretrizes.reauditarConfirma')}
        danger={false}
        pending={reauditar.isPending}
        onConfirm={() => reauditar.mutate()}
      />
    </Card>
  )
}

/* ── Resumo diário (digest) ─────────────────────────────────────────────── */

const SECOES: DigestSection[] = [
  DigestSection.numeros,
  DigestSection.destaques,
  DigestSection.problemas,
  DigestSection.sentimento,
  DigestSection.auditoria,
]

function AbaDiario({ accountId }: { accountId: string | null }) {
  const cfgQuery = useGetDigestConfig(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const cfg = dados(cfgQuery.data)

  if (!accountId) return null

  // O formulário nasce num filho montado só quando a config existe: o estado
  // inicial vem direto das props, sem efeito semeando estado (regra do lint).
  // key força a remontagem na troca de conta: sem ela o formulário guardava o
  // estado da conta anterior e um Salvar gravava a orientação na conta errada.
  // EstadoDaConsulta cobre a falha — antes o esqueleto ficava para sempre.
  return (
    <EstadoDaConsulta
      carregando={cfgQuery.isPending || (!cfg && !cfgQuery.isError)}
      erro={cfgQuery.isError}
      vazio={false}
      aoTentarDeNovo={() => void cfgQuery.refetch()}
      esqueleto={<Skeleton className="h-64 w-full" />}
      tituloDoVazio=""
    >
      {cfg ? (
        <PainelDiario key={accountId} accountId={accountId} cfg={cfg} />
      ) : null}
    </EstadoDaConsulta>
  )
}

function PainelDiario({
  accountId,
  cfg,
}: {
  accountId: string | null
  cfg: DigestConfig
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const destQuery = useListDigestRecipients(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const destinatarios = useMemo(() => dados(destQuery.data) ?? [], [destQuery.data])

  const [ligado, setLigado] = useState(cfg.enabled)
  const [hora, setHora] = useState(cfg.hour)
  const [secoes, setSecoes] = useState<DigestSection[]>(cfg.sections ?? [])
  const [instrucao, setInstrucao] = useState(cfg.instruction ?? '')

  const [previa, setPrevia] = useState<DigestRunResponse | null>(null)
  const [nome, setNome] = useState('')
  const [fone, setFone] = useState('')

  // Enviar agora dispara WhatsApp de verdade e remover tira alguém do envio —
  // os dois passam pelo diálogo (lacuna 15); o clique só o abre.
  const [confirmandoEnvio, setConfirmandoEnvio] = useState(false)
  const [removendoDest, setRemovendoDest] = useState<DigestRecipient | null>(
    null,
  )

  const invalidar = () => {
    void queryClient.invalidateQueries({ queryKey: getGetDigestConfigQueryKey(accountId ?? '') })
    void queryClient.invalidateQueries({
      queryKey: getListDigestRecipientsQueryKey(accountId ?? ''),
    })
  }

  const salvar = useMutation({
    mutationFn: () =>
      setDigestConfig(accountId ?? '', {
        enabled: ligado,
        hour: hora,
        sections: secoes,
        instruction: instrucao || undefined,
      }),
    onSuccess: () => {
      invalidar()
      toast({ title: t('pages.resumos.diario.saved'), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.resumos.diario.saveError'), tone: 'destructive' }),
  })

  const rodar = useMutation({
    mutationFn: (dryRun: boolean) => runDigest(accountId ?? '', { dry_run: dryRun }),
    onSuccess: (resp, dryRun) => {
      const r = dados(resp)
      if (r) setPrevia(r)
      invalidar()
      setConfirmandoEnvio(false)
      if (!dryRun) {
        toast({
          title: t('pages.resumos.diario.sent', { count: r?.sent ?? 0 }),
          tone: 'success',
        })
      }
    },
    onError: () => toast({ title: t('pages.resumos.diario.runError'), tone: 'destructive' }),
  })

  const adicionar = useMutation({
    mutationFn: () => addDigestRecipient(accountId ?? '', { name: nome, phone: fone }),
    onSuccess: () => {
      setNome('')
      setFone('')
      invalidar()
    },
    onError: () => toast({ title: t('pages.resumos.diario.recipientError'), tone: 'destructive' }),
  })

  const remover = useMutation({
    mutationFn: (id: string) => deleteDigestRecipient(accountId ?? '', id),
    onSuccess: () => {
      setRemovendoDest(null)
      invalidar()
    },
    onError: () => toast({ title: t('pages.resumos.diario.recipientError'), tone: 'destructive' }),
  })

  const relatorio = previa?.report ?? cfg.last_report

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <div className="flex flex-col gap-4">
        <Card className="flex flex-col gap-4 p-4">
          <div className="flex items-center justify-between gap-3">
            <div>
              <div className="text-body font-semibold">
                {t('pages.resumos.diario.configTitle')}
              </div>
              <p className="text-caption text-muted-foreground">
                {t('pages.resumos.diario.configHint')}
              </p>
            </div>
            <Switch checked={ligado} onCheckedChange={setLigado} />
          </div>

          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.resumos.diario.hour')}</Label>
            <Select value={String(hora)} onValueChange={(v) => setHora(Number(v))}>
              <SelectTrigger className="w-32">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {Array.from({ length: 24 }, (_, h) => (
                  <SelectItem key={h} value={String(h)}>
                    {String(h).padStart(2, '0')}:00
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {cfg?.timezone ? (
              <p className="text-caption text-muted-foreground">
                {t('pages.resumos.diario.timezone', { tz: cfg.timezone })}
              </p>
            ) : null}
          </div>

          <div className="flex flex-col gap-1.5">
            <Label>{t('pages.resumos.diario.sections')}</Label>
            <div className="flex flex-wrap gap-1.5">
              {SECOES.map((s) => {
                const ativa = secoes.includes(s)
                return (
                  <Button
                    key={s}
                    size="sm"
                    variant={ativa ? 'default' : 'outline'}
                    onClick={() =>
                      setSecoes((prev) => (ativa ? prev.filter((x) => x !== s) : [...prev, s]))
                    }
                  >
                    {t(`pages.resumos.diario.section.${s}`)}
                  </Button>
                )
              })}
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="instrucao">{t('pages.resumos.diario.instruction')}</Label>
            <Textarea
              id="instrucao"
              rows={3}
              value={instrucao}
              onChange={(e) => setInstrucao(e.target.value)}
              placeholder={t('pages.resumos.diario.instructionPlaceholder')}
            />
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button disabled={salvar.isPending} onClick={() => salvar.mutate()}>
              {salvar.isPending ? t('common.saving') : t('common.save')}
            </Button>
            <Button
              variant="outline"
              disabled={rodar.isPending}
              onClick={() => rodar.mutate(true)}
            >
              {t('pages.resumos.diario.preview')}
            </Button>
            <Button
              variant="outline"
              disabled={rodar.isPending || destinatarios.length === 0}
              onClick={() => setConfirmandoEnvio(true)}
            >
              {t('pages.resumos.diario.sendNow')}
            </Button>
          </div>
        </Card>

        <Card className="flex flex-col">
          <div className="flex items-center justify-between border-b px-4 py-3">
            <div className="text-body font-semibold">
              {t('pages.resumos.diario.recipientsTitle')}
            </div>
            <span className="text-caption text-muted-foreground">
              {t('pages.resumos.diario.recipientsHint')}
            </span>
          </div>
          {destinatarios.length === 0 ? (
            <p className="px-4 py-4 text-callout text-muted-foreground">
              {t('pages.resumos.diario.noRecipients')}
            </p>
          ) : (
            <ul className="divide-y">
              {destinatarios.map((d) => (
                <li key={d.id} className="flex items-center gap-3 px-4 py-2.5">
                  <div className="min-w-0 flex-1">
                    <span className="text-callout font-medium">{d.name || d.phone}</span>
                    <span className="ml-2 text-caption text-muted-foreground">{d.phone}</span>
                  </div>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={t('pages.resumos.diario.remove')}
                    disabled={remover.isPending}
                    onClick={() => setRemovendoDest(d)}
                  >
                    <Trash2 aria-hidden className="size-4" />
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <div className="flex flex-wrap items-end gap-2 border-t px-4 py-3">
            <div className="flex flex-1 flex-col gap-1">
              <Label htmlFor="dest-nome">{t('pages.resumos.diario.name')}</Label>
              <Input id="dest-nome" value={nome} onChange={(e) => setNome(e.target.value)} />
            </div>
            <div className="flex flex-1 flex-col gap-1">
              <Label htmlFor="dest-fone">{t('pages.resumos.diario.phone')}</Label>
              <Input
                id="dest-fone"
                value={fone}
                onChange={(e) => setFone(e.target.value)}
                placeholder="5511999998888"
              />
            </div>
            <Button
              disabled={adicionar.isPending || fone.trim() === ''}
              onClick={() => adicionar.mutate()}
            >
              <Plus aria-hidden />
              {t('pages.resumos.diario.add')}
            </Button>
          </div>
        </Card>
      </div>

      <Card className="flex min-h-64 flex-col">
        <div className="flex items-center justify-between border-b px-4 py-3">
          <div className="text-body font-semibold">{t('pages.resumos.diario.reportTitle')}</div>
          {cfg?.last_run_at ? (
            <span className="text-caption text-muted-foreground">
              {t('pages.resumos.diario.lastRun', {
                when: formatarRelativo(cfg.last_run_at) ?? '',
              })}
            </span>
          ) : null}
        </div>
        {relatorio ? (
          <pre className="whitespace-pre-wrap px-4 py-3 font-sans text-callout">{relatorio}</pre>
        ) : (
          <p className="px-4 py-6 text-callout text-muted-foreground">
            {t('pages.resumos.diario.noReport')}
          </p>
        )}
      </Card>

      <ConfirmDialog
        open={confirmandoEnvio}
        onOpenChange={setConfirmandoEnvio}
        title={t('pages.resumos.diario.sendNowTitle')}
        description={t('pages.resumos.diario.sendNowBody', {
          count: destinatarios.length,
        })}
        confirmLabel={t('pages.resumos.diario.sendNowConfirm')}
        danger={false}
        pending={rodar.isPending}
        onConfirm={() => rodar.mutate(false)}
      />

      <ConfirmDialog
        open={removendoDest !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setRemovendoDest(null)
        }}
        title={t('pages.resumos.diario.removeTitle', {
          nome: removendoDest?.name || removendoDest?.phone || '',
        })}
        description={t('pages.resumos.diario.removeBody')}
        confirmLabel={t('pages.resumos.diario.removeConfirm')}
        pending={remover.isPending}
        onConfirm={() => {
          if (removendoDest) remover.mutate(removendoDest.id)
        }}
      />
    </div>
  )
}

function CartaoResumo({ resumo }: { resumo: Summary }) {
  const { t } = useTranslation()
  return (
    <Card className="flex flex-col gap-3 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{resumo.lead_label || t('pages.resumos.noLabel')}</span>
        <Badge tone={TOM_SENTIMENTO[resumo.sentiment]}>
          {t(`pages.resumos.sentiment.${resumo.sentiment}`)}
        </Badge>
        <Badge tone={TOM_AUDITORIA[resumo.audit_status]}>
          {t(`pages.resumos.audit.${resumo.audit_status === 'ok' ? 'conforme' : resumo.audit_status}`)}
        </Badge>
        <span className="ml-auto text-caption text-muted-foreground">
          {formatarRelativo(resumo.created_at) ?? ''}
        </span>
      </div>

      {/* Lacuna 06: o conversation_id existe para isto — o resumo leva à conversa. */}
      <Link
        to="/conversas"
        search={{ conversa: resumo.conversation_id }}
        className="w-fit text-callout font-medium text-foreground underline underline-offset-2 hover:text-primary"
      >
        {t('pages.resumos.openConversation')}
      </Link>

      {resumo.intent ? (
        <p className="text-callout text-muted-foreground">{resumo.intent}</p>
      ) : null}

      <div className="grid gap-3 sm:grid-cols-2">
        <ListaResumo titulo={t('pages.resumos.objections')} itens={resumo.objections} />
        <ListaResumo titulo={t('pages.resumos.nextSteps')} itens={resumo.next_steps} />
      </div>

      {resumo.audit_notes && resumo.audit_notes.length > 0 ? (
        <div className="rounded-md bg-muted/50 px-3 py-2">
          <div className="mb-1 text-caption font-medium text-muted-foreground">
            {t('pages.resumos.auditNotes')}
          </div>
          <ul className="list-inside list-disc text-callout">
            {resumo.audit_notes.map((n, i) => (
              <li key={i}>{n}</li>
            ))}
          </ul>
        </div>
      ) : null}
    </Card>
  )
}

function ListaResumo({ titulo, itens }: { titulo: string; itens?: string[] }) {
  if (!itens || itens.length === 0) return null
  return (
    <div>
      <div className="mb-1 text-caption font-medium text-muted-foreground">{titulo}</div>
      <ul className="list-inside list-disc text-callout">
        {itens.map((it, i) => (
          <li key={i}>{it}</li>
        ))}
      </ul>
    </div>
  )
}
