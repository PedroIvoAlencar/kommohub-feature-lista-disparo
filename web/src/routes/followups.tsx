import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { Pencil, Plus, Trash2, X } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createCadence,
  deleteCadence,
  getListCadencesQueryKey,
  getListEnrollmentsQueryKey,
  stopEnrollment,
  updateCadence,
  useListCadences,
  useListEnrollments,
} from '@/api/gen/endpoints/cadences/cadences'
import {
  EnrollmentStatus,
  type Cadence,
  type CadenceStepInput,
  type Duracao,
  type Enrollment,
  type UnidadeTempo,
} from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { duracaoDeMinutos, minutosDaDuracao } from '@/components/automacoes/rascunho'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { EstadoDaConsulta } from '@/components/ui/estado-da-consulta'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SkeletonTable } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { panelRoute } from '@/routes/panel'
import { followupsSearchSchema } from '@/routes/search'

/** §2.8 — cadências, passos e inscrições. */
export const followupsRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/followups',
  validateSearch: followupsSearchSchema,
  component: FollowupsPage,
})

function FollowupsPage() {
  const { t } = useTranslation()
  const search = followupsRoute.useSearch()
  const navigate = useNavigate({ from: followupsRoute.fullPath })

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">{t('pages.followups.title')}</h1>
        <p className="text-callout text-muted-foreground">{t('pages.followups.subtitle')}</p>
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
          <TabsTrigger value="cadencias">{t('pages.followups.tabCadences')}</TabsTrigger>
          <TabsTrigger value="inscricoes">{t('pages.followups.tabEnrollments')}</TabsTrigger>
        </TabsList>
      </Tabs>

      {search.tab === 'cadencias' ? <AbaCadencias /> : <AbaInscricoes />}
    </div>
  )
}

/* ── Cadências ──────────────────────────────────────────────────────────── */

const UNIDADES: UnidadeTempo[] = ['minuto', 'hora', 'dia']

// esperaDoPasso devolve a unidade que o servidor calculou para o passo e, na
// falta dela, a maior que couber exata nos minutos gravados.
function esperaDoPasso(s: CadenceStepInput): Duracao {
  return s.espera ?? duracaoDeMinutos(s.wait_minutes)
}

// passoComEspera devolve o patch do passo. `wait_minutes` continua junto porque
// é ele que agenda o envio; a unidade existe para quem escreve e para quem lê.
function passoComEspera(d: Duracao): Partial<CadenceStepInput> {
  return { espera: d, wait_minutes: minutosDaDuracao(d) }
}

type RascunhoCadencia = {
  id?: string
  name: string
  description: string
  active: boolean
  business_hours_only: boolean
  steps: CadenceStepInput[]
}

function AbaCadencias() {
  const { t } = useTranslation()
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const query = useListCadences(accountId ?? '', undefined, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const cadencias = useMemo(() => dados(query.data)?.items ?? [], [query.data])

  const [dialogo, setDialogo] = useState<RascunhoCadencia | null>(null)
  const [apagar, setApagar] = useState<Cadence | null>(null)

  const invalidar = () =>
    void queryClient.invalidateQueries({ queryKey: getListCadencesQueryKey(accountId ?? '') })

  const salvar = useMutation({
    mutationFn: async (r: RascunhoCadencia) => {
      if (r.id) {
        await updateCadence(accountId ?? '', r.id, {
          name: r.name,
          description: r.description,
          active: r.active,
          business_hours_only: r.business_hours_only,
          steps: r.steps,
        })
      } else {
        await createCadence(accountId ?? '', {
          name: r.name,
          description: r.description,
          active: r.active,
          business_hours_only: r.business_hours_only,
          steps: r.steps,
        })
      }
    },
    onSuccess: () => {
      invalidar()
      setDialogo(null)
    },
    onError: () => toast({ title: t('pages.followups.saveError'), tone: 'destructive' }),
  })

  const excluir = useMutation({
    mutationFn: (id: string) => deleteCadence(accountId ?? '', id),
    onSuccess: () => {
      invalidar()
      setApagar(null)
    },
    onError: () => {
      setApagar(null)
      toast({ title: t('pages.followups.deleteError'), tone: 'destructive' })
    },
  })

  const nova = (): RascunhoCadencia => ({
    name: '',
    description: '',
    active: true,
    business_hours_only: true,
    steps: [
      { sort: 0, wait_minutes: 60, espera: { valor: 1, unidade: 'hora' }, message_template: '' },
    ],
  })

  return (
    <div className="flex flex-col gap-4">
      <div className="flex justify-end">
        <Button size="sm" onClick={() => setDialogo(nova())}>
          <Plus className="size-4" />
          {t('pages.followups.newCadence')}
        </Button>
      </div>

      {query.isPending && accountId !== null ? (
        <Card className="p-4">
          <SkeletonTable rows={4} />
        </Card>
      ) : query.error ? (
        <EmptyState
          title={t('pages.followups.errorTitle')}
          description={t('pages.followups.errorBody')}
        />
      ) : cadencias.length === 0 ? (
        <EmptyState
          title={t('pages.followups.emptyTitle')}
          description={t('pages.followups.emptyBody')}
        />
      ) : (
        <div className="flex flex-col gap-3">
          {cadencias.map((c) => (
            <Card key={c.id} className="flex flex-col gap-2 p-4">
              <div className="flex items-center gap-2">
                <span className="font-medium">{c.name}</span>
                <Badge tone={c.active ? 'success' : 'neutral'}>
                  {c.active ? t('common.active') : t('common.inactive')}
                </Badge>
                <div className="ml-auto flex gap-2">
                  <button
                    type="button"
                    aria-label={t('common.edit')}
                    className="text-muted-foreground hover:text-foreground"
                    onClick={() =>
                      setDialogo({
                        id: c.id,
                        name: c.name,
                        description: c.description ?? '',
                        active: c.active,
                        business_hours_only: c.business_hours_only,
                        steps: c.steps.map((s) => ({
                          sort: s.sort,
                          wait_minutes: s.wait_minutes,
                          // A unidade vem calculada do servidor; sem ela, um passo
                          // de 4320 reabriria como 4320 minutos.
                          espera: s.espera,
                          message_template: s.message_template,
                        })),
                      })
                    }
                  >
                    <Pencil className="size-4" />
                  </button>
                  <button
                    type="button"
                    aria-label={t('common.delete')}
                    className="text-muted-foreground hover:text-destructive"
                    onClick={() => setApagar(c)}
                  >
                    <Trash2 className="size-4" />
                  </button>
                </div>
              </div>
              {c.description ? (
                <p className="text-callout text-muted-foreground">{c.description}</p>
              ) : null}
              <div className="flex flex-wrap gap-4 text-caption text-muted-foreground">
                <span>{t('pages.followups.stepsCount', { count: c.steps.length })}</span>
                <span>{t('pages.followups.sentCount', { count: c.sent_count })}</span>
                <span>{t('pages.followups.repliedCount', { count: c.replied_count })}</span>
              </div>
            </Card>
          ))}
        </div>
      )}

      {dialogo ? (
        <DialogoCadencia
          rascunho={dialogo}
          pendente={salvar.isPending}
          onCancelar={() => setDialogo(null)}
          onSalvar={(r) => salvar.mutate(r)}
        />
      ) : null}

      <ConfirmDialog
        open={apagar !== null}
        onOpenChange={(o) => !o && setApagar(null)}
        title={t('pages.followups.deleteTitle', { name: apagar?.name ?? '' })}
        description={t('pages.followups.deleteBody')}
        confirmLabel={t('common.delete')}
        pending={excluir.isPending}
        onConfirm={() => apagar && excluir.mutate(apagar.id)}
      />
    </div>
  )
}

function DialogoCadencia({
  rascunho,
  pendente,
  onCancelar,
  onSalvar,
}: {
  rascunho: RascunhoCadencia
  pendente: boolean
  onCancelar: () => void
  onSalvar: (r: RascunhoCadencia) => void
}) {
  const { t } = useTranslation()
  const [r, setR] = useState(rascunho)

  const setStep = (i: number, patch: Partial<CadenceStepInput>) =>
    setR({ ...r, steps: r.steps.map((s, j) => (j === i ? { ...s, ...patch } : s)) })

  const addStep = () =>
    setR({
      ...r,
      steps: [
        ...r.steps,
        {
          sort: r.steps.length,
          wait_minutes: 60,
          espera: { valor: 1, unidade: 'hora' },
          message_template: '',
        },
      ],
    })

  const removeStep = (i: number) =>
    setR({ ...r, steps: r.steps.filter((_, j) => j !== i).map((s, j) => ({ ...s, sort: j })) })

  const valido = r.name.trim() !== '' && r.steps.every((s) => s.message_template.trim() !== '')

  return (
    <Dialog open onOpenChange={(o) => !o && onCancelar()}>
      <DialogContent className="max-h-[85dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {rascunho.id ? t('pages.followups.editCadence') : t('pages.followups.newCadence')}
          </DialogTitle>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (valido) onSalvar({ ...r, name: r.name.trim() })
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="nome">{t('pages.followups.cadenceName')}</Label>
            <Input id="nome" value={r.name} onChange={(e) => setR({ ...r, name: e.target.value })} autoFocus />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="desc">{t('pages.followups.description')}</Label>
            <Input
              id="desc"
              value={r.description}
              onChange={(e) => setR({ ...r, description: e.target.value })}
            />
          </div>
          <div className="flex flex-wrap gap-4">
            <label className="flex items-center gap-2 text-callout">
              <Switch checked={r.active} onCheckedChange={(v) => setR({ ...r, active: v })} />
              {t('common.active')}
            </label>
            <label className="flex items-center gap-2 text-callout">
              <Switch
                checked={r.business_hours_only}
                onCheckedChange={(v) => setR({ ...r, business_hours_only: v })}
              />
              {t('pages.followups.businessHoursOnly')}
            </label>
          </div>

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <Label>{t('pages.followups.steps')}</Label>
              <Button type="button" size="sm" variant="outline" onClick={addStep}>
                <Plus className="size-4" />
                {t('pages.followups.addStep')}
              </Button>
            </div>
            {r.steps.map((s, i) => (
              <div key={i} className="flex flex-col gap-2 rounded-md border p-3">
                <div className="flex items-center gap-2">
                  <span className="text-caption font-medium text-muted-foreground">
                    {t('pages.followups.stepN', { n: i + 1 })}
                  </span>
                  <div className="ml-auto flex items-center gap-1.5">
                    {/* "Espere 3 dias" é como a cadência é pensada; 4320 é como
                        ela é agendada. Os dois seguem indo juntos. */}
                    <Input
                      type="number"
                      min={0}
                      value={esperaDoPasso(s).valor}
                      onChange={(e) =>
                        setStep(
                          i,
                          passoComEspera({
                            ...esperaDoPasso(s),
                            valor: e.target.value === '' ? 0 : Number(e.target.value),
                          }),
                        )
                      }
                      className="w-24"
                      aria-label={t('pages.followups.waitMinutes')}
                    />
                    <Select
                      value={esperaDoPasso(s).unidade}
                      onValueChange={(u) =>
                        setStep(
                          i,
                          passoComEspera({ ...esperaDoPasso(s), unidade: u as UnidadeTempo }),
                        )
                      }
                    >
                      <SelectTrigger className="w-32">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {UNIDADES.map((u) => (
                          <SelectItem key={u} value={u}>
                            {t(`pages.automacoes.unidade.${u}`)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    {r.steps.length > 1 ? (
                      <button
                        type="button"
                        aria-label={t('pages.followups.removeStep')}
                        className="text-muted-foreground hover:text-destructive"
                        onClick={() => removeStep(i)}
                      >
                        <X className="size-4" />
                      </button>
                    ) : null}
                  </div>
                </div>
                <Textarea
                  value={s.message_template}
                  onChange={(e) => setStep(i, { message_template: e.target.value })}
                  placeholder={t('pages.followups.messagePlaceholder')}
                  rows={2}
                />
              </div>
            ))}
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={onCancelar} disabled={pendente}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={pendente || !valido}>
              {pendente ? t('common.saving') : t('common.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/* ── Inscrições ─────────────────────────────────────────────────────────── */

const TOM_INSCRICAO: Record<string, 'success' | 'neutral' | 'warning'> = {
  active: 'success',
  done: 'neutral',
  stopped: 'warning',
}

function AbaInscricoes() {
  const { t } = useTranslation()
  const search = followupsRoute.useSearch()
  const navigate = useNavigate({ from: followupsRoute.fullPath })
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const statusFiltro = search.status !== 'todos' ? (search.status as EnrollmentStatus) : undefined
  const params = useMemo(
    () => (statusFiltro ? { status: statusFiltro } : undefined),
    [statusFiltro],
  )

  const query = useListEnrollments(accountId ?? '', params, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const inscricoes = useMemo(() => dados(query.data)?.items ?? [], [query.data])

  // Parar corta os passos restantes sem volta — o botão só escolhe a inscrição
  // e a mutação espera a confirmação (lacuna 15).
  const [inscricaoParaParar, setInscricaoParaParar] = useState<Enrollment | null>(null)
  const parar = useMutation({
    mutationFn: (id: string) => stopEnrollment(accountId ?? '', id, { reason: 'manual' }),
    onSuccess: () => {
      setInscricaoParaParar(null)
      void queryClient.invalidateQueries({ queryKey: getListEnrollmentsQueryKey(accountId ?? '') })
    },
    onError: () => toast({ title: t('pages.followups.stopError'), tone: 'destructive' }),
  })

  const status = ['todos', 'active', 'stopped', 'done'] as const

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap gap-1">
        {status.map((s) => (
          <Button
            key={s}
            size="sm"
            variant={search.status === s ? 'default' : 'outline'}
            onClick={() =>
              void navigate({ search: (prev) => ({ ...prev, status: s }), replace: true })
            }
          >
            {t(`pages.followups.status.${s}`)}
          </Button>
        ))}
      </div>

      <Card>
        <EstadoDaConsulta
          carregando={query.isPending && accountId !== null}
          erro={query.isError}
          vazio={inscricoes.length === 0}
          aoTentarDeNovo={() => void query.refetch()}
          esqueleto={
            <div className="p-4">
              <SkeletonTable rows={5} />
            </div>
          }
          tituloDoVazio={t('pages.followups.enrollmentsEmptyTitle')}
          descricaoDoVazio={t('pages.followups.enrollmentsEmptyBody')}
        >
          <ul className="divide-y">
            {inscricoes.map((e) => (
              <LinhaInscricao
                key={e.id}
                inscricao={e}
                aoParar={() => setInscricaoParaParar(e)}
                parando={parar.isPending}
              />
            ))}
          </ul>
        </EstadoDaConsulta>
      </Card>

      <ConfirmDialog
        open={inscricaoParaParar !== null}
        onOpenChange={(aberto) => {
          if (!aberto) setInscricaoParaParar(null)
        }}
        title={t('pages.followups.stopTitle', {
          nome:
            inscricaoParaParar?.lead_label ||
            inscricaoParaParar?.phone ||
            t('pages.followups.noLabel'),
        })}
        description={t('pages.followups.stopBody')}
        confirmLabel={t('pages.followups.stop')}
        pending={parar.isPending}
        onConfirm={() => {
          if (inscricaoParaParar) parar.mutate(inscricaoParaParar.id)
        }}
      />
    </div>
  )
}

function LinhaInscricao({
  inscricao,
  aoParar,
  parando,
}: {
  inscricao: Enrollment
  aoParar: () => void
  parando: boolean
}) {
  const { t } = useTranslation()
  return (
    <li className="flex items-center gap-3 px-4 py-3">
      <div className="min-w-0 flex-1">
        {/* A inscrição sempre tem conversa; o nome leva direto a ela. */}
        <Link
          to="/conversas"
          search={{ conversa: inscricao.conversation_id }}
          className="block truncate text-callout font-medium underline-offset-2 hover:underline"
        >
          {inscricao.lead_label || inscricao.phone || t('pages.followups.noLabel')}
        </Link>
        <div className="text-caption text-muted-foreground">
          {inscricao.cadence_label ?? ''} · {t('pages.followups.stepN', { n: inscricao.next_step + 1 })}
        </div>
      </div>
      <Badge tone={TOM_INSCRICAO[inscricao.status] ?? 'neutral'}>
        {t(`pages.followups.status.${inscricao.status}`)}
      </Badge>
      {inscricao.next_run_at ? (
        <span className="hidden text-caption text-muted-foreground sm:inline">
          {formatarRelativo(inscricao.next_run_at) ?? ''}
        </span>
      ) : null}
      {inscricao.status === EnrollmentStatus.active ? (
        <Button size="sm" variant="ghost" onClick={aoParar} disabled={parando}>
          {t('pages.followups.stop')}
        </Button>
      ) : null}
    </li>
  )
}
