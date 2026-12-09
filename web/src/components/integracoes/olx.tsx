import { useState } from 'react'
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
import type { IntegrationAccount, IntegrationAccountPatch, IntegrationAccountStatus } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { CampoCopiavel } from '@/components/contas/campo-copiavel'
import { FormularioDoApp, Passo } from '@/components/integracoes/passo-a-passo'
import type { PropsDoDetalhe } from '@/components/integracoes/registro'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { ABAS_DA_INTEGRACAO } from '@/routes/search'

/**
 * A OLX, pelo app da OLX do próprio cliente — que a OLX libera por e-mail, sem
 * DevCenter. Abre no modal da página de integrações, em duas abas: as contas
 * de anunciante e o app. Ao conectar, o serviço cadastra na OLX os webhooks
 * do chat, dos leads e do status dos anúncios; o que ela recusar aparece na
 * conta, com o botão para conferir de novo.
 */

const SLUG = 'olx'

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
  'vendedor_em_outra_conta',
  'acesso_recusado',
  'falha_interna',
] as const

export function SecaoOLX({ accountId, volta, aba, onAba }: PropsDoDetalhe) {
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
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.olx.erro'), tone: 'destructive' })

  const conectar = useMutation({
    mutationFn: async () => dados(await connectIntegration(accountId, SLUG)),
    onSuccess: (r) => {
      // A autorização acontece na OLX; a volta cai de novo nesta tela.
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
          {t('pages.olx.volta.conectado')}
        </p>
      ) : null}
      {volta?.erro ? (
        <p role="alert" className="rounded-md border border-destructive/40 px-3 py-2 text-callout text-destructive">
          {t(`pages.olx.volta.${erroDaVolta ?? 'troca_recusada'}`)}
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
          <TabsTrigger value="contas">{t('pages.olx.abas.contas')}</TabsTrigger>
          <TabsTrigger value="app">{t('pages.olx.abas.app')}</TabsTrigger>
        </TabsList>

        <TabsContent value="contas" className="flex flex-col gap-3">
          {contas.length > 0 ? (
            <section className="flex flex-col gap-2" aria-label={t('pages.olx.contas')}>
              {contas.map((c) => (
                <ContaOLX key={c.id} accountId={accountId} conta={c} podeEditar={podeEditar} onMudou={recarregar} />
              ))}
            </section>
          ) : (
            <div className="flex flex-col gap-1 rounded-md border border-dashed px-4 py-6 text-center">
              <p className="text-body font-medium">{t('pages.olx.semContas')}</p>
              <p className="text-callout text-muted-foreground">{t('pages.olx.semContasAjuda')}</p>
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            {podeEditar ? (
              <Button onClick={() => conectar.mutate()} disabled={!app?.configured || conectar.isPending}>
                {conectar.isPending ? t('pages.olx.indoParaOLX') : temConectada ? t('pages.olx.conectarOutra') : t('pages.olx.conectar')}
              </Button>
            ) : null}
            {semApp ? (
              <>
                <span className="text-caption text-muted-foreground">{t('pages.olx.semApp')}</span>
                <Button variant="link" size="sm" className="px-0" onClick={() => onAba('app')}>
                  {t('pages.olx.configurarApp')}
                </Button>
              </>
            ) : null}
          </div>
        </TabsContent>

        <TabsContent value="app" className="flex flex-col gap-4">
          <p className="text-callout text-muted-foreground">{t('pages.olx.descricaoDoApp')}</p>
          <ol className="flex flex-col gap-5">
            <Passo n={1} texto={t('pages.olx.passos.pedirApp')} />
            <Passo n={2} texto={t('pages.olx.passos.retorno')}>
              {app ? (
                <CampoCopiavel titulo={t('pages.olx.campos.retorno')} ajuda={t('pages.olx.campos.retornoAjuda')} valor={app.redirect_uri} />
              ) : null}
            </Passo>
            <Passo n={3} texto={t('pages.olx.passos.colarApp')}>
              <FormularioDoApp
                key={`${app?.client_id ?? ''}|${app?.client_secret_hint ?? ''}`}
                accountId={accountId}
                slug={SLUG}
                clientId={app?.client_id ?? ''}
                podeEditar={podeEditar}
                prefixo="olx-app"
                rotulos={{
                  id: t('pages.olx.campos.clientId'),
                  segredo: t('pages.olx.campos.clientSecret'),
                  segredoGravado: app?.client_secret_hint ? t('pages.olx.campos.gravado', { dica: app.client_secret_hint }) : undefined,
                  salvar: t('pages.olx.salvarApp'),
                  salvo: t('pages.olx.appSalvo'),
                  erro: t('pages.olx.erro'),
                }}
                onSalvo={() => {
                  recarregar()
                  // Primeiro app salvo: o próximo passo é conectar a conta.
                  if (semApp) onAba('contas')
                }}
              />
            </Passo>
          </ol>
        </TabsContent>
      </Tabs>
    </div>
  )
}

function ContaOLX({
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
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.olx.erro'), tone: 'destructive' })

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
      toast({ title: t('pages.olx.desconectada') })
    },
    onError: aoFalhar,
  })
  // Conferir recadastra na OLX o webhook que ela recusou ou que sumiu de lá.
  // O que ainda ficar de fora volta como erro, com o motivo da OLX.
  const conferir = useMutation({
    mutationFn: () => syncIntegrationAccount(accountId, SLUG, conta.id),
    onSuccess: () => {
      onMudou()
      toast({ title: t('pages.olx.conferido'), tone: 'success' })
    },
    onError: (e) => {
      onMudou()
      aoFalhar(e)
    },
  })

  const ultima = formatarRelativo(conta.last_notification_at)
  const ativa = conta.status === 'active'

  return (
    <div className="flex flex-col gap-3 rounded-md border p-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col">
          <span className="truncate text-body font-medium">{conta.name || conta.username}</span>
          {conta.name ? <span className="truncate text-caption text-muted-foreground">{conta.username}</span> : null}
          {ativa ? (
            <span className="text-caption text-muted-foreground">
              {ultima ? t('pages.olx.ultimaEntrega', { quando: ultima }) : t('pages.olx.semEntrega')}
            </span>
          ) : null}
        </div>
        <Badge tone={TOM[conta.status]}>{t(`pages.olx.status.${conta.status}`)}</Badge>
      </div>
      {conta.status === 'expired' ? <p className="text-callout">{conta.status_reason ?? t('pages.olx.expirada')}</p> : null}
      {/* Conectada com motivo: algum webhook a OLX não ativou. */}
      {ativa && conta.status_reason ? <p className="text-callout text-warning">{conta.status_reason}</p> : null}
      {ativa && (conta.pending ?? 0) > 0 ? (
        <p className="text-caption text-muted-foreground">{t('pages.olx.pendencias', { count: conta.pending })}</p>
      ) : null}
      {ativa && (conta.failures ?? 0) > 0 ? (
        <p className="text-caption text-warning">{t('pages.olx.falhas', { count: conta.failures })}</p>
      ) : null}

      {ativa ? (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`olx-fonte-${conta.id}`}>{t('pages.olx.fonte')}</Label>
          <Input
            id={`olx-fonte-${conta.id}`}
            className="max-w-xs"
            value={fonte}
            disabled={!podeEditar}
            onChange={(e) => setFonte(e.target.value)}
            onBlur={() => {
              if (fonte.trim() && fonte.trim() !== conta.source_label) ajustar.mutate({ source_label: fonte.trim() })
            }}
          />
        </div>
      ) : null}

      {podeEditar ? (
        <div className="flex flex-wrap gap-2">
          {ativa ? (
            <Button size="sm" variant="outline" onClick={() => conferir.mutate()} disabled={conferir.isPending}>
              {conferir.isPending ? t('pages.olx.conferindo') : t('pages.olx.conferir')}
            </Button>
          ) : null}
          {conta.status !== 'revoked' ? (
            <Button size="sm" variant="ghost" onClick={() => setDesconectando(true)}>
              {t('pages.olx.desconectar')}
            </Button>
          ) : null}
        </div>
      ) : null}

      <ConfirmDialog
        open={desconectando}
        onOpenChange={setDesconectando}
        title={t('pages.olx.desconectarTitulo', { usuario: conta.name || conta.username })}
        description={t('pages.olx.desconectarTexto')}
        confirmLabel={t('pages.olx.desconectar')}
        pending={desconectar.isPending}
        onConfirm={() => desconectar.mutate()}
      />
    </div>
  )
}
