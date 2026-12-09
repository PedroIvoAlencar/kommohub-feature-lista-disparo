import { createRoute, useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { useListIntegrations } from '@/api/gen/endpoints/integrations/integrations'
import type { IntegrationSlug } from '@/api/gen/model'
import { dados } from '@/api/unwrap'
import { CatalogoDeIntegracoes } from '@/components/integracoes/catalogo'
import { DETALHES, LARGURA_DO_MODAL } from '@/components/integracoes/registro'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { EstadoDaConsulta } from '@/components/ui/estado-da-consulta'
import { SkeletonTable } from '@/components/ui/skeleton'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { useContaAtual } from '@/lib/use-conta-atual'
import { panelRoute } from '@/routes/panel'
import { integracoesSearchSchema } from '@/routes/search'

export const integracoesRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/integracoes',
  validateSearch: integracoesSearchSchema,
  component: IntegracoesPage,
})

/**
 * Integrações: o catálogo das plataformas que esta instalação pluga. A
 * configuração de cada uma abre num modal, para a página continuar sendo só
 * o catálogo. Cada conta liga as suas — o catálogo é da instalação, a
 * escolha é da conta.
 *
 * O modal é endereçável (`?integracao=…&aba=…`): é para lá que a volta da
 * autorização na plataforma manda o navegador.
 */
function IntegracoesPage() {
  const { t } = useTranslation()
  const search = integracoesRoute.useSearch()
  const navigate = useNavigate({ from: integracoesRoute.fullPath })
  const accountId = useResolvedAccountId()
  const ehAdmin = useContaAtual()?.role === 'admin'

  const consulta = useListIntegrations(accountId ?? '', { query: { enabled: accountId !== null } })
  const integracoes = dados(consulta.data) ?? []

  // Abrir ou fechar descarta a volta da autorização: o aviso é de uma vez só.
  const abrir = (slug: IntegrationSlug | undefined) =>
    void navigate({ search: () => (slug ? { integracao: slug } : {}), replace: true })

  const aberta = integracoes.find((i) => i.slug === search.integracao && i.enabled)
  const Detalhe = aberta ? DETALHES[aberta.slug] : undefined

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">{t('pages.integracoes.titulo')}</h1>
        <p className="text-callout text-muted-foreground">{t('pages.integracoes.descricao')}</p>
      </div>

      <EstadoDaConsulta
        carregando={accountId === null || consulta.isPending}
        erro={consulta.isError}
        vazio={integracoes.length === 0}
        aoTentarDeNovo={() => void consulta.refetch()}
        esqueleto={<SkeletonTable rows={2} />}
        tituloDoVazio={t('pages.integracoes.vazio')}
        descricaoDoVazio={t('pages.integracoes.vazioAjuda')}
      >
        <CatalogoDeIntegracoes accountId={accountId ?? ''} integracoes={integracoes} ehAdmin={ehAdmin} onAbrir={abrir} />
      </EstadoDaConsulta>

      <Dialog open={Boolean(aberta && Detalhe && accountId)} onOpenChange={(aberto) => (aberto ? undefined : abrir(undefined))}>
        {aberta && Detalhe && accountId ? (
          <DialogContent className={LARGURA_DO_MODAL[aberta.slug] ?? 'max-w-2xl'}>
            <DialogHeader className="pr-6">
              <DialogTitle>{aberta.name}</DialogTitle>
              <DialogDescription>{aberta.description}</DialogDescription>
            </DialogHeader>
            <Detalhe
              key={aberta.slug}
              accountId={accountId}
              volta={{ conectado: search.conectado !== undefined, erro: search.erro }}
              aba={search.aba}
              onAba={(aba) => void navigate({ search: (s) => ({ ...s, aba }), replace: true })}
              filtros={{ periodo: search.periodo, funil: search.funil, canal: search.canal }}
              onFiltros={(f) => void navigate({ search: (s) => ({ ...s, ...f }), replace: true })}
            />
          </DialogContent>
        ) : null}
      </Dialog>
    </div>
  )
}
