import { createRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { Plus } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useResolvedAccountId } from '@/lib/use-account-id'
import { listaDeDisparoSearchSchema } from '@/routes/search'
import { panelRoute } from '@/routes/panel'
import { ListaDeDisparoTable } from '@/components/lista-disparo/lista-disparo-table'

export const listaDisparoRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/lista-disparo',
  validateSearch: listaDeDisparoSearchSchema,
  component: ListaDeDisparoPage,
})

function ListaDeDisparoPage() {
  const { t } = useTranslation()
  const accountId = useResolvedAccountId()

  return (
    <div className="flex flex-col gap-6 p-4 md:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t('pages.listaDisparo.title', 'Lista de Disparo')}</h1>
          <p className="text-callout text-muted-foreground">{t('pages.listaDisparo.subtitle', 'Gerencie as lojas e prepare os disparos.')}</p>
        </div>
        <Button size="sm">
          <Plus className="size-4 mr-2" /> {t('pages.listaDisparo.new', 'Nova Loja')}
        </Button>
      </div>

      <ListaDeDisparoTable accountId={accountId} />
    </div>
  )
}