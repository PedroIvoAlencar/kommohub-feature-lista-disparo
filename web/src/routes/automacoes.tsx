import { useMutation, useQueryClient } from '@tanstack/react-query'
import { createRoute, useNavigate } from '@tanstack/react-router'
import { Pencil, Plus, Trash2, ScrollText } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  createAutomation,
  deleteAutomation,
  getListAutomationsQueryKey,
  toggleAutomation,
  updateAutomation,
  useListAutomations,
} from '@/api/gen/endpoints/automations/automations'
import { TriggerType, type Automation } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { DialogoRegra } from '@/components/automacoes/builder'
import { HistoricoDaRegra } from '@/components/automacoes/historico'
import { paraRascunho, rascunhoNovo, type RascunhoRegra } from '@/components/automacoes/rascunho'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SkeletonTable } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useToast } from '@/components/ui/toast'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { useBuscaNaUrl } from '@/lib/use-busca-na-url'
import { panelRoute } from '@/routes/panel'
import { automacoesSearchSchema, type AutomacaoTab } from '@/routes/search'

/** §2.7 — regras de automação e o filtro "quem a IA atende". */
export const automacoesRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/automacoes',
  validateSearch: automacoesSearchSchema,
  component: AutomacoesPage,
})

const TABS = [
  { value: 'regras', labelKey: 'pages.automacoes.tabRules' },
  { value: 'publico', labelKey: 'pages.automacoes.tabAudience' },
] as const satisfies ReadonlyArray<{ value: AutomacaoTab; labelKey: string }>

function AutomacoesPage() {
  const { t } = useTranslation()
  const search = automacoesRoute.useSearch()
  const navigate = useNavigate({ from: automacoesRoute.fullPath })
  const accountId = useResolvedAccountId()
  const queryClient = useQueryClient()
  const { toast } = useToast()

  const [busca, setBusca] = useBuscaNaUrl(search.q ?? '', (valor) => {
    void navigate({
      search: (prev) => ({ ...prev, q: valor === '' ? undefined : valor }),
      replace: true,
    })
  })

  const query = useListAutomations(accountId ?? '', undefined, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const todas = useMemo(() => dados(query.data)?.items ?? [], [query.data])

  const regras = useMemo(() => {
    const q = search.q?.toLowerCase()
    return todas.filter(
      (r) =>
        (search.tab !== 'publico' || r.trigger_type === TriggerType.responder_lead) &&
        (!search.apenasAtivas || r.active) &&
        (!q || r.name.toLowerCase().includes(q)),
    )
  }, [todas, search.tab, search.apenasAtivas, search.q])

  const [dialogo, setDialogo] = useState<RascunhoRegra | null>(null)
  // Qual regra está com o histórico aberto.
  const [historico, setHistorico] = useState<{ id: string; nome: string } | null>(null)
  const [apagar, setApagar] = useState<Automation | null>(null)

  const invalidar = () =>
    void queryClient.invalidateQueries({ queryKey: getListAutomationsQueryKey(accountId ?? '') })

  const salvar = useMutation({
    mutationFn: async (r: RascunhoRegra) => {
      const corpo = {
        name: r.name,
        trigger_type: r.trigger_type,
        trigger_config: r.trigger_config,
        conditions: r.conditions,
        actions: r.actions,
        active: r.active,
      }
      if (r.id) await updateAutomation(accountId ?? '', r.id, corpo)
      else await createAutomation(accountId ?? '', corpo)
    },
    onSuccess: () => {
      invalidar()
      setDialogo(null)
    },
    onError: () => toast({ title: t('pages.automacoes.saveError'), tone: 'destructive' }),
  })

  const alternar = useMutation({
    mutationFn: (v: { id: string; active: boolean }) =>
      toggleAutomation(accountId ?? '', v.id, { active: v.active }),
    onSuccess: invalidar,
    onError: () => toast({ title: t('pages.automacoes.toggleError'), tone: 'destructive' }),
  })

  const excluir = useMutation({
    mutationFn: (id: string) => deleteAutomation(accountId ?? '', id),
    onSuccess: () => {
      invalidar()
      setApagar(null)
    },
    onError: () => {
      setApagar(null)
      toast({ title: t('pages.automacoes.deleteError'), tone: 'destructive' })
    },
  })

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t('pages.automacoes.title')}</h1>
          <p className="text-callout text-muted-foreground">{t('pages.automacoes.subtitle')}</p>
        </div>
        <Button
          size="sm"
          onClick={() =>
            setDialogo(
              rascunhoNovo(
                search.tab === 'publico'
                  ? TriggerType.responder_lead
                  : TriggerType.mensagem_recebida,
              ),
            )
          }
        >
          <Plus className="size-4" />
          {t('pages.automacoes.newRule')}
        </Button>
      </div>

      <Tabs
        value={search.tab}
        onValueChange={(value) =>
          void navigate({
            search: (prev) => ({ ...prev, tab: value as AutomacaoTab }),
            replace: true,
          })
        }
      >
        <TabsList>
          {TABS.map((tab) => (
            <TabsTrigger key={tab.value} value={tab.value}>
              {t(tab.labelKey)}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      <div className="flex flex-wrap items-center gap-4">
        <Input
          value={busca}
          onChange={(event) => setBusca(event.target.value)}
          placeholder={t('common.searchPlaceholder')}
          className="w-full sm:max-w-xs"
          aria-label={t('common.search')}
        />
        <div className="flex items-center gap-2">
          <Switch
            id="apenas-ativas"
            checked={search.apenasAtivas}
            onCheckedChange={(checked) =>
              void navigate({
                search: (prev) => ({ ...prev, apenasAtivas: checked || undefined }),
                replace: true,
              })
            }
          />
          <Label htmlFor="apenas-ativas">{t('pages.automacoes.onlyActive')}</Label>
        </div>
      </div>

      <Card>
        {query.isPending && accountId !== null ? (
          <div className="p-4">
            <SkeletonTable rows={5} />
          </div>
        ) : query.error ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.automacoes.errorTitle')}
              description={t('pages.automacoes.errorBody')}
            />
          </div>
        ) : regras.length === 0 ? (
          <div className="p-8">
            <EmptyState
              title={t('pages.automacoes.emptyTitle')}
              description={t('pages.automacoes.emptyBody')}
            />
          </div>
        ) : (
          <ul className="divide-y">
            {regras.map((r) => (
              <li key={r.id} className="flex items-center gap-3 px-4 py-3">
                <Switch
                  checked={r.active}
                  disabled={alternar.isPending}
                  onCheckedChange={(v) => alternar.mutate({ id: r.id, active: v })}
                  aria-label={t('pages.automacoes.toggle')}
                />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-callout font-medium">{r.name}</div>
                  <div className="flex flex-wrap items-center gap-2 text-caption text-muted-foreground">
                    <Badge tone="outline">{t(`pages.automacoes.trigger.${r.trigger_type}`)}</Badge>
                    {r.conditions.length > 0 ? (
                      <span>{t('pages.automacoes.conditionsCount', { count: r.conditions.length })}</span>
                    ) : null}
                    <span>{t('pages.automacoes.actionsCount', { count: r.actions.length })}</span>
                    <span>{t('pages.automacoes.execCount', { count: r.exec_count })}</span>
                  </div>
                </div>
                <button
                  type="button"
                  aria-label={t('pages.automacoes.history')}
                  title={t('pages.automacoes.history')}
                  className="text-muted-foreground hover:text-foreground"
                  onClick={() => setHistorico({ id: r.id, nome: r.name })}
                >
                  <ScrollText className="size-4" />
                </button>
                <button
                  type="button"
                  aria-label={t('common.edit')}
                  className="text-muted-foreground hover:text-foreground"
                  onClick={() => setDialogo(paraRascunho(r))}
                >
                  <Pencil className="size-4" />
                </button>
                <button
                  type="button"
                  aria-label={t('common.delete')}
                  className="text-muted-foreground hover:text-destructive"
                  onClick={() => setApagar(r)}
                >
                  <Trash2 className="size-4" />
                </button>
              </li>
            ))}
          </ul>
        )}
      </Card>

      {historico && accountId ? (
        <HistoricoDaRegra
          accountId={accountId}
          automationId={historico.id}
          nome={historico.nome}
          onFechar={() => setHistorico(null)}
        />
      ) : null}

      {dialogo && accountId ? (
        <DialogoRegra
          rascunho={dialogo}
          accountId={accountId}
          pendente={salvar.isPending}
          onCancelar={() => setDialogo(null)}
          onSalvar={(r) => salvar.mutate(r)}
        />
      ) : null}

      <ConfirmDialog
        open={apagar !== null}
        onOpenChange={(o) => !o && setApagar(null)}
        title={t('pages.automacoes.deleteTitle', { name: apagar?.name ?? '' })}
        description={t('pages.automacoes.deleteBody')}
        confirmLabel={t('common.delete')}
        pending={excluir.isPending}
        onConfirm={() => apagar && excluir.mutate(apagar.id)}
      />
    </div>
  )
}
