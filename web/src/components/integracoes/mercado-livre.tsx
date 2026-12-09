import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import {
  connectIntegration,
  disconnectIntegrationAccount,
  getGetIntegrationAppQueryKey,
  getListIntegrationAccountsQueryKey,
  getListIntegrationsQueryKey,
  syncIntegrationAccount,
  updateIntegrationAccount,
  useGetIntegrationApp,
  useListIntegrationAccounts,
} from '@/api/gen/endpoints/integrations/integrations'
import { useListAllStages, useListPipelines } from '@/api/gen/endpoints/pipelines/pipelines'
import type { IntegrationAccount, IntegrationAccountPatch, IntegrationAccountStatus } from '@/api/gen/model'
import { mensagemDoErro, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { CampoCopiavel } from '@/components/contas/campo-copiavel'
import { FormularioDoApp, Passo } from '@/components/integracoes/passo-a-passo'
import type { PropsDoDetalhe } from '@/components/integracoes/registro'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { ABAS_DA_INTEGRACAO } from '@/routes/search'

/**
 * O Mercado Livre, pelo app do Mercado Livre do próprio cliente. Abre no modal
 * da página de integrações, em duas abas: as contas de vendedor (o uso do dia
 * a dia) e o app (o passo a passo do DevCenter, feito uma vez). Cada valor que
 * precisa ir para o DevCenter tem o botão de copiar.
 */

const SLUG = 'mercadolivre'

const TOM: Record<IntegrationAccountStatus, 'success' | 'warning' | 'neutral'> = {
  active: 'success',
  expired: 'warning',
  revoked: 'neutral',
}

/** Motivos que a volta da autorização traz na URL (`erro`). */
const ERROS_DA_VOLTA = [
  'estado_invalido',
  'autorizacao_negada',
  'retorno_incompleto',
  'app_ausente',
  'troca_recusada',
  'vendedor_ilegivel',
  'falha_interna',
] as const

/** Valor do Select para "sem etapa escolhida" — o Radix não aceita string vazia. */
const ETAPA_PADRAO = '__entrada__'

export function SecaoMercadoLivre({ accountId, volta, aba, onAba }: PropsDoDetalhe) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { toast } = useToast()
  const podeEditar = usePodeAjustarEnvios()

  const appQuery = useGetIntegrationApp(accountId, SLUG)
  const app = dados(appQuery.data)
  const contas = dados(useListIntegrationAccounts(accountId, SLUG).data) ?? []

  const recarregar = () => {
    void queryClient.invalidateQueries({ queryKey: getGetIntegrationAppQueryKey(accountId, SLUG) })
    void queryClient.invalidateQueries({ queryKey: getListIntegrationAccountsQueryKey(accountId, SLUG) })
    void queryClient.invalidateQueries({ queryKey: getListIntegrationsQueryKey(accountId) })
  }
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.mercadoLivre.erro'), tone: 'destructive' })

  const conectar = useMutation({
    mutationFn: async () => dados(await connectIntegration(accountId, SLUG)),
    onSuccess: (r) => {
      // A autorização acontece no Mercado Livre; a volta cai de novo nesta tela.
      if (r?.authorize_url) window.location.assign(r.authorize_url)
    },
    onError: aoFalhar,
  })

  const erroDaVolta = ERROS_DA_VOLTA.find((e) => e === volta?.erro)
  const temConectada = contas.some((c) => c.status === 'active')
  const semApp = app !== undefined && !app.configured
  // Sem app salvo não há o que conectar: o modal abre no passo a passo.
  const abaAberta = aba ?? (semApp ? 'app' : 'contas')

  return (
    <div className="flex flex-col gap-4">
      {volta?.conectado ? (
        <p role="status" className="rounded-md border border-border px-3 py-2 text-callout">
          {t('pages.mercadoLivre.volta.conectado')}
        </p>
      ) : null}
      {volta?.erro ? (
        <p role="alert" className="rounded-md border border-destructive/40 px-3 py-2 text-callout text-destructive">
          {t(`pages.mercadoLivre.volta.${erroDaVolta ?? 'troca_recusada'}`)}
        </p>
      ) : null}
      {appQuery.isError ? (
        <p role="alert" className="rounded-md border border-destructive/40 px-3 py-2 text-callout text-destructive">
          {mensagemDoErro(appQuery.error) ?? t('pages.integracoes.foraDoAr')}
        </p>
      ) : null}

      <Tabs
        value={abaAberta}
        onValueChange={(v) => {
          const proxima = ABAS_DA_INTEGRACAO.find((a) => a === v)
          if (proxima) onAba(proxima)
        }}
      >
        <TabsList>
          <TabsTrigger value="contas">{t('pages.mercadoLivre.abas.contas')}</TabsTrigger>
          <TabsTrigger value="app">{t('pages.mercadoLivre.abas.app')}</TabsTrigger>
        </TabsList>

        <TabsContent value="contas" className="flex flex-col gap-3">
          {contas.length > 0 ? (
            <section className="flex flex-col gap-2" aria-label={t('pages.mercadoLivre.contas')}>
              {contas.map((c) => (
                <ContaMercadoLivre key={c.id} accountId={accountId} conta={c} podeEditar={podeEditar} onMudou={recarregar} />
              ))}
            </section>
          ) : (
            <div className="flex flex-col gap-1 rounded-md border border-dashed px-4 py-6 text-center">
              <p className="text-body font-medium">{t('pages.mercadoLivre.semContas')}</p>
              <p className="text-callout text-muted-foreground">{t('pages.mercadoLivre.semContasAjuda')}</p>
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            {podeEditar ? (
              <Button onClick={() => conectar.mutate()} disabled={!app?.configured || conectar.isPending}>
                {conectar.isPending
                  ? t('pages.mercadoLivre.indoParaML')
                  : temConectada
                    ? t('pages.mercadoLivre.conectarOutra')
                    : t('pages.mercadoLivre.conectar')}
              </Button>
            ) : null}
            {semApp ? (
              <>
                <span className="text-caption text-muted-foreground">{t('pages.mercadoLivre.semApp')}</span>
                <Button variant="link" size="sm" className="px-0" onClick={() => onAba('app')}>
                  {t('pages.mercadoLivre.configurarApp')}
                </Button>
              </>
            ) : null}
          </div>
        </TabsContent>

        <TabsContent value="app" className="flex flex-col gap-4">
          <p className="text-callout text-muted-foreground">{t('pages.mercadoLivre.descricaoDoApp')}</p>
          <ol className="flex flex-col gap-5">
            <Passo n={1} texto={t('pages.mercadoLivre.passos.criarApp')} />
            <Passo n={2} texto={t('pages.mercadoLivre.passos.colarApp')}>
              <FormularioDoApp
                key={`${app?.client_id ?? ''}|${app?.client_secret_hint ?? ''}`}
                accountId={accountId}
                slug={SLUG}
                clientId={app?.client_id ?? ''}
                podeEditar={podeEditar}
                prefixo="ml-app"
                numerico
                rotulos={{
                  id: t('pages.mercadoLivre.campos.appId'),
                  segredo: t('pages.mercadoLivre.campos.appSecret'),
                  segredoGravado: app?.client_secret_hint
                    ? t('pages.mercadoLivre.campos.gravado', { dica: app.client_secret_hint })
                    : undefined,
                  salvar: t('pages.mercadoLivre.salvarApp'),
                  salvo: t('pages.mercadoLivre.appSalvo'),
                  erro: t('pages.mercadoLivre.erro'),
                }}
                onSalvo={() => {
                  recarregar()
                  // Primeiro app salvo: o próximo passo é conectar a conta.
                  if (semApp) onAba('contas')
                }}
              />
            </Passo>
            <Passo n={3} texto={t('pages.mercadoLivre.passos.retorno')}>
              {app ? (
                <CampoCopiavel
                  titulo={t('pages.mercadoLivre.campos.retorno')}
                  ajuda={t('pages.mercadoLivre.campos.retornoAjuda')}
                  valor={app.redirect_uri}
                />
              ) : null}
            </Passo>
            <Passo n={4} texto={t('pages.mercadoLivre.passos.notificacoes')}>
              {app ? (
                <CampoCopiavel
                  titulo={t('pages.mercadoLivre.campos.notificacoes')}
                  ajuda={t('pages.mercadoLivre.campos.notificacoesAjuda')}
                  valor={app.notifications_url}
                />
              ) : null}
            </Passo>
          </ol>
        </TabsContent>
      </Tabs>
    </div>
  )
}

function ContaMercadoLivre({
  accountId,
  conta,
  podeEditar,
  onMudou,
}: {
  accountId: string
  conta: IntegrationAccount
  podeEditar: boolean
  onMudou: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [fonte, setFonte] = useState(conta.source_label)
  const [desconectando, setDesconectando] = useState(false)
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.mercadoLivre.erro'), tone: 'destructive' })

  const ajustar = useMutation({
    mutationFn: (patch: IntegrationAccountPatch) => updateIntegrationAccount(accountId, SLUG, conta.id, patch),
    onSuccess: onMudou,
    onError: aoFalhar,
  })
  const desconectar = useMutation({
    mutationFn: () => disconnectIntegrationAccount(accountId, SLUG, conta.id),
    onSuccess: () => {
      setDesconectando(false)
      onMudou()
      toast({ title: t('pages.mercadoLivre.desconectada') })
    },
    onError: aoFalhar,
  })
  const sincronizar = useMutation({
    mutationFn: () => syncIntegrationAccount(accountId, SLUG, conta.id),
    onSuccess: () => toast({ title: t('pages.mercadoLivre.sincronizado'), tone: 'success' }),
    onError: aoFalhar,
  })

  const ultima = formatarRelativo(conta.last_notification_at)
  const ativa = conta.status === 'active'

  return (
    <div className="flex flex-col gap-3 rounded-md border p-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex flex-col">
          <span className="text-body font-medium">{conta.username || conta.external_id}</span>
          {conta.name ? <span className="text-caption text-muted-foreground">{conta.name}</span> : null}
          {ativa ? (
            <span className="text-caption text-muted-foreground">
              {ultima ? t('pages.mercadoLivre.ultimaNotificacao', { quando: ultima }) : t('pages.mercadoLivre.semNotificacao')}
            </span>
          ) : null}
        </div>
        <Badge tone={TOM[conta.status]}>{t(`pages.mercadoLivre.status.${conta.status}`)}</Badge>
      </div>
      {conta.status === 'expired' ? <p className="text-callout">{conta.status_reason ?? t('pages.mercadoLivre.expirada')}</p> : null}
      {ativa && (conta.pending ?? 0) > 0 ? (
        <p className="text-caption text-muted-foreground">{t('pages.mercadoLivre.pendencias', { count: conta.pending })}</p>
      ) : null}
      {ativa && (conta.failures ?? 0) > 0 ? (
        <p className="text-caption text-warning">{t('pages.mercadoLivre.falhas', { count: conta.failures })}</p>
      ) : null}

      {ativa ? (
        <>
          <div className="flex flex-col gap-1">
            <label className="flex items-center gap-2 text-callout">
              <Switch
                checked={conta.ai_public_enabled}
                onCheckedChange={(v) => ajustar.mutate({ ai_public_enabled: v })}
                disabled={!podeEditar || ajustar.isPending}
              />
              {t('pages.mercadoLivre.iaPerguntas')}
            </label>
            <p className="pl-11 text-caption text-warning">{t('pages.mercadoLivre.iaPerguntasAviso')}</p>
          </div>
          <label className="flex items-center gap-2 text-callout">
            <Switch
              checked={conta.ai_enabled}
              onCheckedChange={(v) => ajustar.mutate({ ai_enabled: v })}
              disabled={!podeEditar || ajustar.isPending}
            />
            {t('pages.mercadoLivre.iaPosVenda')}
          </label>
          <LeadPorPedido accountId={accountId} conta={conta} podeEditar={podeEditar} pendente={ajustar.isPending} ajustar={(p) => ajustar.mutate(p)} />
          <div className="flex flex-col gap-1">
            <label className="flex items-center gap-2 text-callout">
              <Switch
                checked={conta.use_as_catalog}
                onCheckedChange={(v) => ajustar.mutate({ use_as_catalog: v })}
                disabled={!podeEditar || ajustar.isPending}
              />
              {t('pages.mercadoLivre.catalogo')}
            </label>
            {conta.use_as_catalog ? <EstadoDoCatalogo conta={conta} /> : null}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`ml-fonte-${conta.id}`}>{t('pages.mercadoLivre.fonte')}</Label>
            <Input
              id={`ml-fonte-${conta.id}`}
              className="max-w-xs"
              value={fonte}
              disabled={!podeEditar}
              onChange={(e) => setFonte(e.target.value)}
              onBlur={() => {
                if (fonte.trim() && fonte.trim() !== conta.source_label) ajustar.mutate({ source_label: fonte.trim() })
              }}
            />
          </div>
        </>
      ) : null}

      {podeEditar ? (
        <div className="flex flex-wrap gap-2">
          {ativa ? (
            <Button size="sm" variant="outline" onClick={() => sincronizar.mutate()} disabled={sincronizar.isPending}>
              {sincronizar.isPending ? t('pages.mercadoLivre.sincronizando') : t('pages.mercadoLivre.sincronizar')}
            </Button>
          ) : null}
          {conta.status !== 'revoked' ? (
            <Button size="sm" variant="ghost" onClick={() => setDesconectando(true)}>
              {t('pages.mercadoLivre.desconectar')}
            </Button>
          ) : null}
        </div>
      ) : null}

      <ConfirmDialog
        open={desconectando}
        onOpenChange={setDesconectando}
        title={t('pages.mercadoLivre.desconectarTitulo', { usuario: conta.username || conta.external_id })}
        description={t('pages.mercadoLivre.desconectarTexto')}
        confirmLabel={t('pages.mercadoLivre.desconectar')}
        pending={desconectar.isPending}
        onConfirm={() => desconectar.mutate()}
      />
    </div>
  )
}

/**
 * O catálogo ligado: quantos anúncios entraram e quando foram lidos — ou que a
 * primeira leitura ainda está em curso. A busca da IA é uma ferramenta do
 * agente que nasce desligada, então o lembrete fica aqui, onde se liga o
 * catálogo.
 */
function EstadoDoCatalogo({ conta }: { conta: IntegrationAccount }) {
  const { t } = useTranslation()
  const lido = formatarRelativo(conta.catalog_synced_at)
  return (
    <div className="flex flex-col gap-0.5 pl-11">
      {conta.catalog_error ? <p className="text-caption text-warning">{conta.catalog_error}</p> : null}
      <p className="text-caption text-muted-foreground">
        {lido
          ? t('pages.mercadoLivre.catalogoPronto', { count: conta.catalog_items ?? 0, quando: lido })
          : t('pages.mercadoLivre.catalogoCarregando')}
      </p>
      <p className="text-caption text-muted-foreground">{t('pages.mercadoLivre.catalogoFerramenta')}</p>
    </div>
  )
}

/**
 * Venda vira lead: o interruptor e a etapa em que o lead entra. A etapa é
 * escolhida pelo id (lacuna 11) e rotulada "Funil › Etapa", porque funis
 * diferentes costumam ter etapas homônimas.
 */
function LeadPorPedido({
  accountId,
  conta,
  podeEditar,
  pendente,
  ajustar,
}: {
  accountId: string
  conta: IntegrationAccount
  podeEditar: boolean
  pendente: boolean
  ajustar: (p: IntegrationAccountPatch) => void
}) {
  const { t } = useTranslation()
  const opts = { query: { enabled: conta.lead_from_orders, retry: tentarSalvoNaoImplementado } }
  const funis = dados(useListPipelines(accountId, opts).data)
  const etapas = dados(useListAllStages(accountId, opts).data)
  const opcoes = useMemo(() => {
    const nomeFunil = new Map((funis ?? []).map((f) => [f.id, f.name]))
    return (etapas ?? []).map((e) => ({
      id: e.id,
      label: nomeFunil.has(e.pipeline_id) ? `${nomeFunil.get(e.pipeline_id)} › ${e.name}` : e.name,
    }))
  }, [funis, etapas])
  const idEtapa = `ml-etapa-${conta.id}`

  return (
    <div className="flex flex-col gap-2">
      <label className="flex items-center gap-2 text-callout">
        <Switch
          checked={conta.lead_from_orders}
          onCheckedChange={(v) => ajustar({ lead_from_orders: v })}
          disabled={!podeEditar || pendente}
        />
        {t('pages.mercadoLivre.leadPorPedido')}
      </label>
      {conta.lead_from_orders ? (
        <div className="flex max-w-sm flex-col gap-1.5 pl-11">
          <Label htmlFor={idEtapa}>{t('pages.mercadoLivre.etapaDoPedido')}</Label>
          <Select
            value={conta.lead_stage_id ?? ETAPA_PADRAO}
            onValueChange={(v) => ajustar(v === ETAPA_PADRAO ? { clear_lead_stage: true } : { lead_stage_id: v })}
            disabled={!podeEditar || pendente}
          >
            <SelectTrigger id={idEtapa}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ETAPA_PADRAO}>{t('pages.mercadoLivre.etapaPadrao')}</SelectItem>
              {opcoes.map((o) => (
                <SelectItem key={o.id} value={o.id}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      ) : null}
    </div>
  )
}
