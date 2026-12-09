import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { useListAutomationRuns } from '@/api/gen/endpoints/automations/automations'
import type { AutomationRun } from '@/api/gen/model'
import { Badge } from '@/components/ui/badge'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EstadoDaConsulta } from '@/components/ui/estado-da-consulta'
import { dados } from '@/api/unwrap'
import { formatarRelativo } from '@/lib/date'

/**
 * O histórico de execuções de uma regra.
 *
 * Sem esta tela, uma automação que não funciona é indistinguível de uma que
 * nunca foi acionada — e as duas se parecem com "está tudo bem". O que o
 * operador precisa ver é a frase que o motor escreveu: "condição não casou" é
 * um problema; "a etapa X não existe nesta conta" é outro bem diferente, e o
 * conserto de cada um está em lugar oposto.
 */
export function HistoricoDaRegra({
  accountId,
  automationId,
  nome,
  onFechar,
}: {
  accountId: string
  automationId: string
  nome: string
  onFechar: () => void
}) {
  const { t } = useTranslation()
  // O terceiro argumento são os filtros da rota; as opções do react-query vêm
  // depois deles.
  const consulta = useListAutomationRuns(accountId, automationId, undefined, {
    query: { refetchOnWindowFocus: true },
  })
  const runs: AutomationRun[] = dados(consulta.data)?.items ?? []
  const falhas = runs.filter((r) => !r.ok).length

  return (
    <Dialog open onOpenChange={(aberto) => (aberto ? undefined : onFechar())}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t('pages.automacoes.historyTitle', { nome })}</DialogTitle>
          <DialogDescription>
            {runs.length === 0
              ? t('pages.automacoes.historyEmptyHelp')
              : t('pages.automacoes.historyHelp', { total: runs.length, falhas })}
          </DialogDescription>
        </DialogHeader>

        <EstadoDaConsulta
          carregando={consulta.isPending}
          erro={consulta.isError}
          vazio={runs.length === 0}
          aoTentarDeNovo={() => void consulta.refetch()}
          tituloDoVazio={t('pages.automacoes.historyEmpty')}
        >
          <ul className="flex max-h-[60vh] flex-col gap-2 overflow-y-auto">
            {runs.map((r) => (
              <li
                key={r.id}
                className="flex flex-col gap-1 rounded-md border px-3 py-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  {r.conversation_id ? (
                    // A execução aconteceu numa conversa; o nome leva a ela.
                    <Link
                      to="/conversas"
                      search={{ conversa: r.conversation_id }}
                      className="text-callout font-medium underline-offset-2 hover:underline"
                    >
                      {r.lead_label || t('pages.automacoes.historyNoLead')}
                    </Link>
                  ) : (
                    <span className="text-callout font-medium">
                      {r.lead_label || t('pages.automacoes.historyNoLead')}
                    </span>
                  )}
                  <span className="flex items-center gap-2">
                    {r.duration_ms ? (
                      <span className="text-caption text-muted-foreground">{r.duration_ms} ms</span>
                    ) : null}
                    <Badge tone={r.ok ? 'success' : 'destructive'}>
                      {t(r.ok ? 'pages.automacoes.historyOk' : 'pages.automacoes.historyFail')}
                    </Badge>
                  </span>
                </div>

                {/* O texto do motor é a informação: é ele que separa "não casou"
                    de "casou e a etapa não existe". Vai inteiro, sem cortar.
                    A cor vem do ok, não de qual campo trouxe o texto: o schema do
                    v1 só tem `result`, então a falha chega por ali — pintar de
                    cinza faria o erro passar despercebido, que é o oposto do que
                    esta tela existe para fazer. */}
                {r.error || r.result ? (
                  <p className={r.ok ? 'text-caption text-muted-foreground' : 'text-caption text-destructive'}>
                    {r.error || r.result}
                  </p>
                ) : null}

                {/* Tempo relativo, como na lista de conversas — o operador quer
                    saber "foi agora?" antes de saber a data exata. */}
                <span className="text-caption text-muted-foreground">
                  {formatarRelativo(r.created_at) ?? ''}
                </span>
              </li>
            ))}
          </ul>
        </EstadoDaConsulta>
      </DialogContent>
    </Dialog>
  )
}
