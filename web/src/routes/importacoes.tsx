import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, Link, useNavigate } from '@tanstack/react-router'
import { Check, FileSpreadsheet } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import {
  deleteLeadImport,
  getGetLeadImportQueryKey,
  getListLeadImportsQueryKey,
  setLeadImportMapping,
  useGetLeadImport,
  useListLeadImports,
} from '@/api/gen/endpoints/lead-imports/lead-imports'
import type { ImportOptions, ImportPreview, LeadImport, LeadImportStatus } from '@/api/gen/model'
import { mensagemDoErro, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { paraOContrato, type ValorDoDestino } from '@/components/importacao/destinos'
import { PassoArquivo } from '@/components/importacao/passo-arquivo'
import { PassoColunas } from '@/components/importacao/passo-colunas'
import { PassoResultado } from '@/components/importacao/passo-resultado'
import { PassoRevisao } from '@/components/importacao/passo-revisao'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { PageHeader, PageShell } from '@/components/ui/page-header'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { usePodeImportarLeads } from '@/lib/permissoes'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { cn } from '@/lib/utils'
import { panelRoute } from '@/routes/panel'

const TOM_DO_STATUS: Record<LeadImportStatus, 'neutral' | 'primary' | 'success' | 'warning' | 'destructive'> = {
  draft: 'neutral',
  validated: 'neutral',
  running: 'primary',
  done: 'success',
  cancelled: 'warning',
  failed: 'destructive',
  expired: 'neutral',
}

/* ── /importacoes: soltar o arquivo + histórico ─────────────────────────── */

export const importacoesRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/importacoes',
  component: ImportacoesPage,
})

function ImportacoesPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const accountId = useResolvedAccountId()
  const podeImportar = usePodeImportarLeads()
  const historicoQuery = useListLeadImports(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const historico = dados(historicoQuery.data)?.items ?? []

  return (
    <PageShell>
      <PageHeader title={t('pages.importacao.titulo')} subtitle={t('pages.importacao.subtitulo')} />
      <EtapasDoAssistente atual={1} />

      {accountId && podeImportar ? (
        <PassoArquivo
          accountId={accountId}
          onEnviado={(imp) =>
            void navigate({ to: '/importacoes/$importId', params: { importId: imp.id } })
          }
        />
      ) : accountId ? (
        <EmptyState icon={FileSpreadsheet} title={t('pages.importacao.semPermissao')} description={t('pages.importacao.semPermissaoDica')} />
      ) : null}

      <section className="flex flex-col gap-2">
        <h2 className="text-headline">{t('pages.importacao.historico')}</h2>
        {historicoQuery.isPending && accountId !== null ? (
          <Skeleton className="h-24" />
        ) : historico.length === 0 ? (
          <p className="text-callout text-muted-foreground">{t('pages.importacao.historicoVazio')}</p>
        ) : (
          <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
            {historico.map((imp) => (
              <li key={imp.id}>
                <Link
                  to="/importacoes/$importId"
                  params={{ importId: imp.id }}
                  className="flex flex-wrap items-center gap-x-3 gap-y-1 p-3 hover:bg-muted/60"
                >
                  <span className="min-w-0 flex-1 truncate font-medium">{imp.file_name}</span>
                  <span className="text-callout tabular-nums text-muted-foreground">
                    {imp.status === 'done' || imp.status === 'running'
                      ? t('pages.importacao.resumo', {
                          criados: imp.counters.created,
                          atualizados: imp.counters.updated,
                        })
                      : t('pages.importacao.linhas', { count: imp.total_rows })}
                  </span>
                  <Badge tone={TOM_DO_STATUS[imp.status]} className="text-caption">
                    {t(`pages.importacao.status.${imp.status}`)}
                  </Badge>
                  <span className="text-caption text-muted-foreground">{formatarRelativo(imp.created_at)}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>
    </PageShell>
  )
}

/* ── /importacoes/$importId: colunas → revisão → resultado ──────────────── */

const importacaoSearchSchema = z.object({
  /**
   * Passo pedido. Só vale o que o estado permite: rascunho não tem revisão, e
   * importação que já rodou só mostra o resultado. É da URL para "voltar às
   * colunas" sobreviver a um recarregamento.
   */
  passo: z.enum(['colunas', 'revisao']).optional().catch(undefined),
})

export const importacaoRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/importacoes/$importId',
  validateSearch: importacaoSearchSchema,
  component: ImportacaoPage,
})

function ImportacaoPage() {
  const { t } = useTranslation()
  const { importId } = importacaoRoute.useParams()
  const search = importacaoRoute.useSearch()
  const navigate = useNavigate({ from: importacaoRoute.fullPath })
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const [previa, setPrevia] = useState<ImportPreview>()
  const [descartando, setDescartando] = useState(false)

  const query = useGetLeadImport(accountId ?? '', importId, {
    query: {
      enabled: accountId !== null,
      retry: tentarSalvoNaoImplementado,
      // Reserva do tempo real: enquanto roda, confere a cada 2 s.
      refetchInterval: (q) => (dados(q.state.data)?.status === 'running' ? 2_000 : false),
    },
  })
  const importacao = dados(query.data)

  const guardar = (imp: LeadImport) => {
    queryClient.setQueryData(getGetLeadImportQueryKey(accountId ?? '', imp.id), imp)
    void queryClient.invalidateQueries({ queryKey: getListLeadImportsQueryKey(accountId ?? '') })
  }

  const calcular = useMutation({
    mutationFn: async (entrada: { escolhas?: Record<number, ValorDoDestino>; opcoes?: ImportOptions }) => {
      if (!importacao) throw new Error('importação ainda não carregou')
      const r = dados(
        await setLeadImportMapping(accountId ?? '', importId, {
          mapping: entrada.escolhas ? paraOContrato(entrada.escolhas) : importacao.mapping,
          options: entrada.opcoes ?? importacao.options,
        }),
      )
      if (!r) throw new Error('a API não devolveu a prévia')
      return r
    },
    onSuccess: (r) => {
      setPrevia(r)
      guardar(r.import)
      void navigate({ search: { passo: 'revisao' }, replace: true })
    },
    onError: (erro) =>
      toast({ title: mensagemDoErro(erro) ?? t('pages.importacao.revisao.previaErro'), tone: 'destructive' }),
  })

  // Voltou para a revisão sem a prévia em memória (recarregou a página):
  // recalcula com o que está salvo — o servidor é quem sabe a prévia.
  const passo = importacao ? passoDe(importacao, search.passo) : undefined
  const precisaDePrevia = passo === 3 && !previa
  const { mutate: calcularPrevia, isPending: calculando, isError: previaFalhou } = calcular
  useEffect(() => {
    if (precisaDePrevia && !calculando && !previaFalhou) calcularPrevia({})
  }, [precisaDePrevia, calculando, previaFalhou, calcularPrevia])

  const descartar = useMutation({
    mutationFn: () => deleteLeadImport(accountId ?? '', importId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: getListLeadImportsQueryKey(accountId ?? '') })
      void navigate({ to: '/importacoes' })
    },
    onError: (erro) => {
      setDescartando(false)
      toast({ title: mensagemDoErro(erro) ?? t('pages.importacao.descartarErro'), tone: 'destructive' })
    },
  })

  if (query.isError) {
    return (
      <PageShell>
        <EmptyState
          icon={FileSpreadsheet}
          title={t('pages.importacao.naoEncontrada')}
          action={
            <Button asChild size="sm">
              <Link to="/importacoes">{t('pages.importacao.voltarHistorico')}</Link>
            </Button>
          }
        />
      </PageShell>
    )
  }
  if (!accountId || !importacao || passo === undefined) {
    return (
      <PageShell>
        <Skeleton className="h-8 w-64" />
        <Skeleton className="h-64" />
      </PageShell>
    )
  }

  const jaRodou = passo === 4

  return (
    <PageShell>
      <PageHeader
        title={importacao.file_name}
        subtitle={t('pages.importacao.enviada', { quando: formatarRelativo(importacao.created_at) ?? '' })}
        actions={
          jaRodou ? null : (
            <Button variant="ghost" size="sm" onClick={() => setDescartando(true)}>
              {t('pages.importacao.descartar')}
            </Button>
          )
        }
      />
      <EtapasDoAssistente atual={passo} />

      {passo === 2 ? (
        <PassoColunas
          key={`${importacao.encoding}:${importacao.delimiter}:${importacao.header_row}`}
          accountId={accountId}
          importacao={importacao}
          pendente={calcular.isPending}
          onContinuar={(escolhas) => calcular.mutate({ escolhas })}
          onRelida={(imp) => {
            setPrevia(undefined)
            guardar(imp)
          }}
        />
      ) : passo === 3 ? (
        <PassoRevisao
          key={importacao.plan_hash ?? 'sem-plano'}
          accountId={accountId}
          importacao={importacao}
          previa={previa}
          recalculando={calcular.isPending}
          onRecalcular={(opcoes) => calcular.mutate({ opcoes })}
          onVoltar={() => void navigate({ search: { passo: 'colunas' }, replace: true })}
          onExecutada={(imp) => {
            setPrevia(undefined)
            guardar(imp)
          }}
        />
      ) : (
        <PassoResultado accountId={accountId} importacao={importacao} onCancelada={guardar} />
      )}

      <ConfirmDialog
        open={descartando}
        onOpenChange={setDescartando}
        pending={descartar.isPending}
        title={t('pages.importacao.descartarTitulo')}
        description={t('pages.importacao.descartarTexto')}
        confirmLabel={t('pages.importacao.descartar')}
        onConfirm={() => descartar.mutate()}
      />
    </PageShell>
  )
}

/**
 * O passo que o estado permite. Importação que já rodou só tem resultado;
 * revisão exige o mapeamento confirmado (`validated`); o resto é colunas.
 */
function passoDe(imp: LeadImport, pedido: 'colunas' | 'revisao' | undefined): 2 | 3 | 4 {
  if (imp.status !== 'draft' && imp.status !== 'validated') return 4
  if (imp.status === 'validated' && pedido !== 'colunas') return 3
  return 2
}

/** Onde a pessoa está no assistente. Passo feito ganha o check. */
function EtapasDoAssistente({ atual }: { atual: 1 | 2 | 3 | 4 }) {
  const { t } = useTranslation()
  const passos = ['arquivo', 'colunas', 'revisao', 'resultado'] as const
  return (
    <ol className="flex flex-wrap items-center gap-x-4 gap-y-2" aria-label={t('pages.importacao.passos')}>
      {passos.map((p, i) => {
        const n = i + 1
        const feito = n < atual
        const aqui = n === atual
        return (
          <li key={p} aria-current={aqui ? 'step' : undefined} className="flex items-center gap-2">
            <span
              className={cn(
                'flex size-6 items-center justify-center rounded-full border text-caption tabular-nums',
                aqui && 'border-foreground bg-foreground text-background',
                feito && 'border-foreground text-foreground',
                !aqui && !feito && 'border-border text-muted-foreground',
              )}
            >
              {feito ? <Check className="size-3.5" aria-hidden /> : n}
            </span>
            <span className={cn('text-callout', aqui ? 'font-semibold' : 'text-muted-foreground')}>
              {t(`pages.importacao.passo.${p}`)}
            </span>
          </li>
        )
      })}
    </ol>
  )
}
