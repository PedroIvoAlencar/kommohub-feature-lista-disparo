import { useMutation } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Download } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  cancelLeadImport,
  getGetLeadImportReportUrl,
  useListLeadImportRows,
} from '@/api/gen/endpoints/lead-imports/lead-imports'
import type { LeadImport } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { apiBaixar } from '@/api/http'
import { dados } from '@/api/unwrap'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { useToast } from '@/components/ui/toast'

/**
 * Passo 4: andamento e desfecho. O progresso chega pelo tempo real (um evento
 * por lote) e, como reserva, pelo polling da rota enquanto roda. As linhas que
 * não viraram lead aparecem com o motivo, e o relatório devolve a planilha com
 * o resultado de cada linha — é nele que se corrige e reimporta.
 */
export function PassoResultado({
  accountId,
  importacao,
  onCancelada,
}: {
  accountId: string
  importacao: LeadImport
  onCancelada: (imp: LeadImport) => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [cancelando, setCancelando] = useState(false)
  const rodando = importacao.status === 'running'
  const c = importacao.counters
  const pct = importacao.total_rows > 0 ? Math.min(100, Math.round((c.processed / importacao.total_rows) * 100)) : 0

  const errosQuery = useListLeadImportRows(
    accountId,
    importacao.id,
    { status: 'error', per_page: 50 },
    { query: { enabled: c.failed > 0 } },
  )
  const linhasComErro = dados(errosQuery.data)?.items ?? []

  const cancelar = useMutation({
    mutationFn: async () => {
      const imp = dados(await cancelLeadImport(accountId, importacao.id))
      if (!imp) throw new Error('a API não devolveu a importação')
      return imp
    },
    onSuccess: (imp) => {
      setCancelando(false)
      onCancelada(imp)
    },
    onError: (erro) => {
      setCancelando(false)
      toast({ title: mensagemDoErro(erro) ?? t('pages.importacao.resultado.cancelarErro'), tone: 'destructive' })
    },
  })

  const baixar = useMutation({
    mutationFn: () => apiBaixar(getGetLeadImportReportUrl(accountId, importacao.id)),
    onSuccess: (blob) => {
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = t('pages.importacao.resultado.nomeRelatorio', {
        arquivo: importacao.file_name.replace(/\.[^.]+$/, ''),
      })
      a.click()
      URL.revokeObjectURL(url)
    },
    onError: () => toast({ title: t('pages.importacao.resultado.baixarErro'), tone: 'destructive' }),
  })

  return (
    <div className="flex flex-col gap-5">
      <section className="flex flex-col gap-2">
        <div className="flex items-baseline justify-between gap-2">
          <h2 className="text-headline">{t(`pages.importacao.status.${importacao.status}`)}</h2>
          <span className="text-callout tabular-nums text-muted-foreground">
            {t('pages.importacao.resultado.progresso', {
              feitas: c.processed.toLocaleString('pt-BR'),
              total: importacao.total_rows.toLocaleString('pt-BR'),
            })}
          </span>
        </div>
        <div
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={pct}
          aria-label={t('pages.importacao.resultado.progressoRotulo')}
          className="h-2 overflow-hidden rounded-full bg-muted"
        >
          <div className="h-full bg-foreground transition-[width] duration-500" style={{ width: `${pct}%` }} />
        </div>
      </section>

      <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {(
          [
            ['criados', c.created],
            ['atualizados', c.updated],
            ['pulados', c.skipped],
            ['comErro', c.failed],
          ] as const
        ).map(([chave, valor]) => (
          <div key={chave} className="flex flex-col gap-0.5 rounded-lg border border-border p-3">
            <dt className="order-2 text-caption text-muted-foreground">{t(`pages.importacao.resultado.${chave}`)}</dt>
            <dd className="text-title tabular-nums">{valor.toLocaleString('pt-BR')}</dd>
          </div>
        ))}
      </dl>

      {importacao.status === 'failed' && importacao.warnings.length > 0 ? (
        <p role="alert" className="text-callout text-destructive">
          {importacao.warnings[importacao.warnings.length - 1]}
        </p>
      ) : null}

      {linhasComErro.length > 0 ? (
        <section className="flex flex-col gap-2">
          <h2 className="text-headline">{t('pages.importacao.resultado.linhasComErro')}</h2>
          <ul className="flex flex-col divide-y divide-border rounded-lg border border-border">
            {linhasComErro.map((l) => (
              <li key={l.line} className="flex flex-col gap-0.5 p-3">
                <span className="text-caption tabular-nums text-muted-foreground">
                  {t('pages.importacao.linha', { n: l.line })}
                  {l.phone ? ` · ${l.phone}` : ''}
                </span>
                {l.problems.map((p, i) => (
                  <span key={i} className="text-callout">
                    {p.message}
                  </span>
                ))}
              </li>
            ))}
          </ul>
          {c.failed > linhasComErro.length ? (
            <p className="text-caption text-muted-foreground">
              {t('pages.importacao.resultado.maisNoRelatorio', { count: c.failed - linhasComErro.length })}
            </p>
          ) : null}
        </section>
      ) : null}

      <div className="flex flex-wrap items-center gap-2">
        {rodando ? (
          <Button variant="outline" onClick={() => setCancelando(true)}>
            {t('pages.importacao.resultado.cancelar')}
          </Button>
        ) : (
          <>
            <Button asChild>
              <Link to="/funis" search={{ visao: 'quadro' }}>
                {t('pages.importacao.resultado.verQuadro')}
              </Link>
            </Button>
            <Button asChild variant="outline">
              <Link to="/conversas" search={{ importados: true }}>
                {t('pages.importacao.resultado.verAguardando')}
              </Link>
            </Button>
          </>
        )}
        <Button variant="ghost" onClick={() => baixar.mutate()} disabled={baixar.isPending || rodando}>
          <Download className="size-4" />
          {t('pages.importacao.resultado.baixar')}
        </Button>
      </div>

      <ConfirmDialog
        open={cancelando}
        onOpenChange={setCancelando}
        pending={cancelar.isPending}
        title={t('pages.importacao.resultado.cancelarTitulo')}
        description={t('pages.importacao.resultado.cancelarTexto', { feitas: c.processed })}
        confirmLabel={t('pages.importacao.resultado.cancelar')}
        onConfirm={() => cancelar.mutate()}
      />
    </div>
  )
}
