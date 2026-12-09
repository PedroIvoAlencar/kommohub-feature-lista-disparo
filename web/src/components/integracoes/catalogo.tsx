import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Plug } from 'lucide-react'

import {
  disableIntegration,
  enableIntegration,
  getListIntegrationAccountsQueryKey,
  getListIntegrationsQueryKey,
} from '@/api/gen/endpoints/integrations/integrations'
import type { Integration, IntegrationSlug } from '@/api/gen/model'
import { mensagemDoErro } from '@/api/erros'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { useToast } from '@/components/ui/toast'

/**
 * O catálogo: um card por integração desta instalação. Adicionar e remover são
 * do administrador da conta — é ele quem decide que conversas e leads de
 * outra plataforma entram aqui. Remover passa por confirmação (lacuna 15).
 * A configuração de cada uma não mora no card: "Configurar" abre o modal.
 */
export function CatalogoDeIntegracoes({
  accountId,
  integracoes,
  ehAdmin,
  onAbrir,
}: {
  accountId: string
  integracoes: Integration[]
  ehAdmin: boolean
  onAbrir: (slug: IntegrationSlug | undefined) => void
}) {
  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
      {integracoes.map((i) => (
        <CardDaIntegracao key={i.slug} accountId={accountId} integracao={i} ehAdmin={ehAdmin} onAbrir={onAbrir} />
      ))}
    </div>
  )
}

const CAPACIDADES = ['channel', 'leads', 'catalog', 'ai_models', 'sales_funnel'] as const

/** As nativas não conectam conta de outra plataforma: não há "contas conectadas". */
function nativa(i: Integration): boolean {
  return Boolean(i.capabilities.ai_models || i.capabilities.sales_funnel)
}

/** A variante do texto para o tipo da integração: a de plataforma fala de app e contas. */
function textoPorTipo<T extends 'adicionada' | 'removerTexto'>(i: Integration, base: T) {
  if (i.capabilities.ai_models) return `${base}Modelos` as const
  if (i.capabilities.sales_funnel) return `${base}Funil` as const
  return base
}

function CardDaIntegracao({
  accountId,
  integracao,
  ehAdmin,
  onAbrir,
}: {
  accountId: string
  integracao: Integration
  ehAdmin: boolean
  onAbrir: (slug: IntegrationSlug | undefined) => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [removendo, setRemovendo] = useState(false)

  const recarregar = () => {
    void queryClient.invalidateQueries({ queryKey: getListIntegrationsQueryKey(accountId) })
    void queryClient.invalidateQueries({ queryKey: getListIntegrationAccountsQueryKey(accountId, integracao.slug) })
  }
  const aoFalhar = (e: unknown) => toast({ title: mensagemDoErro(e) ?? t('pages.integracoes.erro'), tone: 'destructive' })

  const adicionar = useMutation({
    mutationFn: () => enableIntegration(accountId, integracao.slug),
    onSuccess: () => {
      recarregar()
      onAbrir(integracao.slug)
      // O Hermes e a Máquina não têm app nem contas: o próximo passo é outro.
      toast({ title: t(`pages.integracoes.${textoPorTipo(integracao, 'adicionada')}`), tone: 'success' })
    },
    onError: aoFalhar,
  })
  const remover = useMutation({
    mutationFn: () => disableIntegration(accountId, integracao.slug),
    onSuccess: () => {
      setRemovendo(false)
      recarregar()
      onAbrir(undefined)
      toast({ title: t('pages.integracoes.removida') })
    },
    onError: aoFalhar,
  })

  return (
    <Card className="flex flex-col gap-3 p-4">
      <div className="flex items-start justify-between gap-2">
        <div className="flex items-center gap-2">
          <Plug className="h-4 w-4 text-muted-foreground" aria-hidden />
          <span className="text-body font-medium">{integracao.name}</span>
        </div>
        {integracao.enabled ? <Badge tone="success">{t('pages.integracoes.ativa')}</Badge> : null}
      </div>
      {integracao.description ? <p className="text-callout text-muted-foreground">{integracao.description}</p> : null}
      <div className="flex flex-wrap gap-1.5">
        {CAPACIDADES.filter((c) => integracao.capabilities[c]).map((c) => (
          <Badge key={c} tone="outline">
            {t(`pages.integracoes.capacidades.${c}`)}
          </Badge>
        ))}
      </div>
      {integracao.enabled && !nativa(integracao) ? (
        <p className="text-caption text-muted-foreground">
          {t('pages.integracoes.contasConectadas', { count: integracao.connected_accounts })}
        </p>
      ) : null}
      {!integracao.available ? <p className="text-caption text-warning">{t('pages.integracoes.foraDoAr')}</p> : null}

      <div className="mt-auto flex flex-wrap gap-2">
        {integracao.enabled ? (
          <Button size="sm" onClick={() => onAbrir(integracao.slug)}>
            {integracao.capabilities.sales_funnel ? t('pages.integracoes.abrirPainel') : t('pages.integracoes.configurar')}
          </Button>
        ) : ehAdmin ? (
          <Button size="sm" onClick={() => adicionar.mutate()} disabled={adicionar.isPending}>
            {adicionar.isPending ? t('pages.integracoes.adicionando') : t('pages.integracoes.adicionar')}
          </Button>
        ) : (
          <p className="text-caption text-muted-foreground">{t('pages.integracoes.soAdmin')}</p>
        )}
        {integracao.enabled && ehAdmin ? (
          <Button size="sm" variant="ghost" onClick={() => setRemovendo(true)}>
            {t('pages.integracoes.remover')}
          </Button>
        ) : null}
      </div>

      <ConfirmDialog
        open={removendo}
        onOpenChange={setRemovendo}
        title={t('pages.integracoes.removerTitulo', { nome: integracao.name })}
        description={t(`pages.integracoes.${textoPorTipo(integracao, 'removerTexto')}`)}
        confirmLabel={t('pages.integracoes.remover')}
        pending={remover.isPending}
        onConfirm={() => remover.mutate()}
      />
    </Card>
  )
}
