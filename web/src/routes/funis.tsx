import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { ChevronDown, ChevronUp, FileSpreadsheet, Pencil, Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createPipeline,
  createStage,
  deletePipeline,
  deleteStage,
  getListPipelinesQueryKey,
  getListStagesQueryKey,
  reorderStages,
  updatePipeline,
  updateStage,
  useListPipelines,
  useListStages,
} from '@/api/gen/endpoints/pipelines/pipelines'
import type { Pipeline, Stage } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { SyncBadge } from '@/components/kommo/sync-badge'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { AcaoDeLinha, AcoesDeLinha } from '@/components/ui/row-actions'
import { Segmented } from '@/components/ui/segmented'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SkeletonTable } from '@/components/ui/skeleton'
import { useToast } from '@/components/ui/toast'
import { usePodeImportarLeads } from '@/lib/permissoes'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { QuadroDoFunil } from '@/components/funis/quadro'
import { useContaSolo } from '@/lib/use-conta-atual'
import { panelRoute } from '@/routes/panel'
import { funisSearchSchema } from '@/routes/search'

/** §2.3 — funis e etapas, com reordenação que persiste (lacuna 02). */
export const funisRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/funis',
  validateSearch: funisSearchSchema,
  component: FunisPage,
})

function FunisPage() {
  const { t } = useTranslation()
  const podeImportar = usePodeImportarLeads()
  const search = funisRoute.useSearch()
  const navigate = useNavigate({ from: funisRoute.fullPath })
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const funisQuery = useListPipelines(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const funis = useMemo(() => dados(funisQuery.data) ?? [], [funisQuery.data])
  const funilSelecionado = search.funil ?? funis[0]?.id ?? null

  const [dialogoFunil, setDialogoFunil] = useState<{
    modo: 'criar' | 'editar'
    funil?: Pipeline
  } | null>(null)
  const [apagarFunil, setApagarFunil] = useState<Pipeline | null>(null)

  const invalidarFunis = () =>
    void queryClient.invalidateQueries({ queryKey: getListPipelinesQueryKey(accountId ?? '') })

  const salvarFunil = useMutation({
    mutationFn: async (v: { id?: string; name: string }) => {
      if (v.id) await updatePipeline(accountId ?? '', v.id, { name: v.name })
      else await createPipeline(accountId ?? '', { name: v.name })
    },
    onSuccess: () => {
      invalidarFunis()
      setDialogoFunil(null)
    },
    onError: () => toast({ title: t('pages.funis.saveError'), tone: 'destructive' }),
  })

  const excluirFunil = useMutation({
    mutationFn: (id: string) => deletePipeline(accountId ?? '', id),
    onSuccess: () => {
      invalidarFunis()
      setApagarFunil(null)
    },
    onError: () => {
      setApagarFunil(null)
      toast({
        title: t('pages.funis.deleteError'),
        description: t('pages.funis.deleteConflict'),
        tone: 'destructive',
      })
    },
  })

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t('pages.funis.title')}</h1>
          <p className="text-callout text-muted-foreground">{t('pages.funis.subtitle')}</p>
        </div>
        <div className="flex items-center gap-2">
          <Segmented
            value={search.visao}
            onChange={(v) =>
              void navigate({ search: (prev) => ({ ...prev, visao: v }), replace: true })
            }
            label={t('pages.funis.viewLabel')}
            options={(['lista', 'quadro'] as const).map((v) => ({
              value: v,
              label: t(`pages.funis.view.${v}`),
            }))}
          />
          {podeImportar ? (
            <Button asChild size="sm" variant="outline">
              <Link to="/importacoes">
                <FileSpreadsheet className="size-4" />
                {t('pages.importacao.botao')}
              </Link>
            </Button>
          ) : null}
          <Button size="sm" onClick={() => setDialogoFunil({ modo: 'criar' })}>
            <Plus className="size-4" />
            {t('pages.funis.newPipeline')}
          </Button>
        </div>
      </div>

      {search.visao === 'quadro' ? (
        /*
         * O quadro precisa da largura toda: espremido ao lado da lista de
         * funis, sobravam duas colunas e meia. A escolha do funil vira um
         * select em cima, e o CRM ganha a tela.
         */
        <div className="flex min-h-0 flex-1 flex-col gap-3">
          <Select
            value={funilSelecionado ?? ''}
            onValueChange={(id) =>
              void navigate({ search: (prev) => ({ ...prev, funil: id }), replace: true })
            }
          >
            <SelectTrigger className="w-64" aria-label={t('pages.funis.pipelines')}>
              <SelectValue placeholder={t('pages.funis.selectPipeline')} />
            </SelectTrigger>
            <SelectContent>
              {funis.map((f) => (
                <SelectItem key={f.id} value={f.id}>
                  {f.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          {funilSelecionado && accountId ? (
            <QuadroDoFunil accountId={accountId} pipelineId={funilSelecionado} />
          ) : (
            <Card className="flex items-center justify-center p-10 text-callout text-muted-foreground">
              {t('pages.funis.selectPipeline')}
            </Card>
          )}
        </div>
      ) : (
      <div className="grid gap-4 lg:grid-cols-[minmax(0,20rem)_1fr]">
        <Card className="flex flex-col">
          <div className="border-b px-4 py-3 text-body font-semibold">
            {t('pages.funis.pipelines')}
          </div>
          {funisQuery.isPending && accountId !== null ? (
            <div className="p-4">
              <SkeletonTable rows={4} />
            </div>
          ) : funis.length === 0 ? (
            <div className="p-6">
              <EmptyState
                title={t('pages.funis.emptyTitle')}
                description={t('pages.funis.emptyBody')}
              />
            </div>
          ) : (
            <ul className="divide-y">
              {funis.map((f) => (
                <li
                  key={f.id}
                  className={
                    f.id === funilSelecionado
                      ? 'flex items-center gap-2 bg-muted/50 px-4 py-2.5'
                      : 'flex items-center gap-2 px-4 py-2.5'
                  }
                >
                  <button
                    type="button"
                    className="min-w-0 flex-1 text-left"
                    onClick={() =>
                      void navigate({
                        search: (prev) => ({ ...prev, funil: f.id }),
                        replace: true,
                      })
                    }
                  >
                    <div className="truncate text-callout font-medium">{f.name}</div>
                    <div className="text-caption text-muted-foreground">
                      {t('pages.funis.stageCount', { count: f.stage_count ?? 0 })}
                    </div>
                  </button>
                  <AcoesDeLinha>
                    <AcaoDeLinha
                      icone={Pencil}
                      rotulo={t('pages.funis.editPipelineNamed', { name: f.name })}
                      onClick={() => setDialogoFunil({ modo: 'editar', funil: f })}
                    />
                    <AcaoDeLinha
                      icone={Trash2}
                      destrutiva
                      rotulo={t('pages.funis.deletePipelineNamed', { name: f.name })}
                      onClick={() => setApagarFunil(f)}
                    />
                  </AcoesDeLinha>
                </li>
              ))}
            </ul>
          )}
        </Card>

        {funilSelecionado ? (
          <PainelEtapas accountId={accountId} pipelineId={funilSelecionado} />
        ) : (
          <Card className="flex items-center justify-center p-10 text-callout text-muted-foreground">
            {t('pages.funis.selectPipeline')}
          </Card>
        )}
      </div>
      )}

      {dialogoFunil ? (
        <DialogoNome
          titulo={
            dialogoFunil.modo === 'criar'
              ? t('pages.funis.newPipeline')
              : t('pages.funis.editPipeline')
          }
          label={t('pages.funis.pipelineName')}
          valorInicial={dialogoFunil.funil?.name ?? ''}
          pendente={salvarFunil.isPending}
          onCancelar={() => setDialogoFunil(null)}
          onSalvar={(name) => salvarFunil.mutate({ id: dialogoFunil.funil?.id, name })}
        />
      ) : null}

      <ConfirmDialog
        open={apagarFunil !== null}
        onOpenChange={(o) => !o && setApagarFunil(null)}
        title={t('pages.funis.deleteTitle', { name: apagarFunil?.name ?? '' })}
        description={t('pages.funis.deleteBody')}
        confirmLabel={t('common.delete')}
        pending={excluirFunil.isPending}
        onConfirm={() => apagarFunil && excluirFunil.mutate(apagarFunil.id)}
      />
    </div>
  )
}

/* ── Etapas ─────────────────────────────────────────────────────────────── */

function PainelEtapas({ accountId, pipelineId }: { accountId: string | null; pipelineId: string }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  // Conta solo não sincroniza com CRM — o badge de sync viraria um "local"
  // eterno, sugerindo pendência onde não existe nenhuma.
  const solo = useContaSolo()

  const query = useListStages(accountId ?? '', pipelineId, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const etapas = useMemo(() => dados(query.data) ?? [], [query.data])

  const [dialogoEtapa, setDialogoEtapa] = useState<{
    modo: 'criar' | 'editar'
    etapa?: Stage
  } | null>(null)
  const [apagarEtapa, setApagarEtapa] = useState<Stage | null>(null)

  const invalidar = () => {
    void queryClient.invalidateQueries({
      queryKey: getListStagesQueryKey(accountId ?? '', pipelineId),
    })
    void queryClient.invalidateQueries({ queryKey: getListPipelinesQueryKey(accountId ?? '') })
  }

  const salvarEtapa = useMutation({
    mutationFn: async (v: { id?: string; name: string; color: string }) => {
      if (v.id) await updateStage(accountId ?? '', v.id, { name: v.name, color: v.color })
      else await createStage(accountId ?? '', pipelineId, { name: v.name, color: v.color })
    },
    onSuccess: () => {
      invalidar()
      setDialogoEtapa(null)
    },
    onError: () => toast({ title: t('pages.funis.saveError'), tone: 'destructive' }),
  })

  const excluirEtapa = useMutation({
    mutationFn: (id: string) => deleteStage(accountId ?? '', id),
    onSuccess: () => {
      invalidar()
      setApagarEtapa(null)
    },
    onError: () => {
      setApagarEtapa(null)
      toast({ title: t('pages.funis.deleteError'), tone: 'destructive' })
    },
  })

  const reordenar = useMutation({
    mutationFn: (ids: string[]) => reorderStages(accountId ?? '', pipelineId, { stage_ids: ids }),
    onSuccess: invalidar,
    onError: () => toast({ title: t('pages.funis.reorderError'), tone: 'destructive' }),
  })

  const mover = (index: number, delta: number) => {
    const alvo = index + delta
    if (alvo < 0 || alvo >= etapas.length) return
    const ids = etapas.map((e) => e.id)
    const tmp = ids[index]!
    ids[index] = ids[alvo]!
    ids[alvo] = tmp
    reordenar.mutate(ids)
  }

  return (
    <Card className="flex flex-col">
      <div className="flex items-center justify-between border-b px-4 py-3">
        <span className="text-body font-semibold">{t('pages.funis.stages')}</span>
        <Button size="sm" variant="outline" onClick={() => setDialogoEtapa({ modo: 'criar' })}>
          <Plus className="size-4" />
          {t('pages.funis.newStage')}
        </Button>
      </div>

      {query.isPending && accountId !== null ? (
        <div className="p-4">
          <SkeletonTable rows={5} />
        </div>
      ) : etapas.length === 0 ? (
        <div className="p-6">
          <EmptyState
            title={t('pages.funis.stagesEmptyTitle')}
            description={t('pages.funis.stagesEmptyBody')}
          />
        </div>
      ) : (
        <ul className="divide-y">
          {etapas.map((e, i) => (
            <li key={e.id} className="flex items-center gap-3 px-4 py-2.5">
              <span
                className="size-3 shrink-0 rounded-full"
                style={{ backgroundColor: e.color || '#94A3B8' }}
              />
              <span className="min-w-0 flex-1 truncate text-callout font-medium">{e.name}</span>
              {solo ? null : <SyncBadge state={e.sync_state} />}
              <div className="flex items-center">
                <button
                  type="button"
                  aria-label={t('pages.funis.moveUp')}
                  disabled={i === 0 || reordenar.isPending}
                  className="text-muted-foreground hover:text-foreground disabled:opacity-30"
                  onClick={() => mover(i, -1)}
                >
                  <ChevronUp className="size-4" />
                </button>
                <button
                  type="button"
                  aria-label={t('pages.funis.moveDown')}
                  disabled={i === etapas.length - 1 || reordenar.isPending}
                  className="text-muted-foreground hover:text-foreground disabled:opacity-30"
                  onClick={() => mover(i, 1)}
                >
                  <ChevronDown className="size-4" />
                </button>
              </div>
              <button
                type="button"
                aria-label={t('common.edit')}
                className="text-muted-foreground hover:text-foreground"
                onClick={() => setDialogoEtapa({ modo: 'editar', etapa: e })}
              >
                <Pencil className="size-4" />
              </button>
              <button
                type="button"
                aria-label={t('common.delete')}
                className="text-muted-foreground hover:text-destructive"
                onClick={() => setApagarEtapa(e)}
              >
                <Trash2 className="size-4" />
              </button>
            </li>
          ))}
        </ul>
      )}

      {dialogoEtapa ? (
        <DialogoNome
          titulo={
            dialogoEtapa.modo === 'criar' ? t('pages.funis.newStage') : t('pages.funis.editStage')
          }
          label={t('pages.funis.stageName')}
          valorInicial={dialogoEtapa.etapa?.name ?? ''}
          corInicial={dialogoEtapa.etapa?.color ?? '#94A3B8'}
          comCor
          pendente={salvarEtapa.isPending}
          onCancelar={() => setDialogoEtapa(null)}
          onSalvar={(name, color) =>
            salvarEtapa.mutate({ id: dialogoEtapa.etapa?.id, name, color: color ?? '#94A3B8' })
          }
        />
      ) : null}

      <ConfirmDialog
        open={apagarEtapa !== null}
        onOpenChange={(o) => !o && setApagarEtapa(null)}
        title={t('pages.funis.deleteStageTitle', { name: apagarEtapa?.name ?? '' })}
        description={t('pages.funis.deleteStageBody')}
        confirmLabel={t('common.delete')}
        pending={excluirEtapa.isPending}
        onConfirm={() => apagarEtapa && excluirEtapa.mutate(apagarEtapa.id)}
      />
    </Card>
  )
}

/* ── Diálogo de nome (+ cor opcional) ───────────────────────────────────── */

function DialogoNome({
  titulo,
  label,
  valorInicial,
  corInicial = '#94A3B8',
  comCor = false,
  pendente,
  onCancelar,
  onSalvar,
}: {
  titulo: string
  label: string
  valorInicial: string
  corInicial?: string
  comCor?: boolean
  pendente: boolean
  onCancelar: () => void
  onSalvar: (nome: string, cor?: string) => void
}) {
  const { t } = useTranslation()
  const [nome, setNome] = useState(valorInicial)
  const [cor, setCor] = useState(corInicial)

  return (
    <Dialog open onOpenChange={(o) => !o && onCancelar()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{titulo}</DialogTitle>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (nome.trim()) onSalvar(nome.trim(), comCor ? cor : undefined)
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="nome">{label}</Label>
            <Input id="nome" value={nome} onChange={(e) => setNome(e.target.value)} autoFocus />
          </div>
          {comCor ? (
            <div className="flex items-center gap-2">
              <Label htmlFor="cor">{t('pages.funis.stageColor')}</Label>
              <input
                id="cor"
                type="color"
                value={cor}
                onChange={(e) => setCor(e.target.value)}
                className="h-8 w-12 cursor-pointer rounded border bg-transparent"
              />
            </div>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onCancelar} disabled={pendente}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={pendente || nome.trim() === ''}>
              {pendente ? t('common.saving') : t('common.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
