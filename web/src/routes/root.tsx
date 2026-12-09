import type { QueryClient } from '@tanstack/react-query'
import {
  createRootRouteWithContext,
  Link,
  Outlet,
} from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'

export interface RouterContext {
  queryClient: QueryClient
}

export const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: RootComponent,
  notFoundComponent: NotFound,
  errorComponent: RouteError,
})

function RootComponent() {
  return <Outlet />
}

function NotFound() {
  const { t } = useTranslation()
  return (
    <div className="flex min-h-dvh items-center justify-center p-6">
      <EmptyState
        title={t('common.notFound')}
        description={t('common.notFoundBody')}
        action={
          <Button asChild size="sm">
            <Link to="/dashboard">{t('common.backToDashboard')}</Link>
          </Button>
        }
      />
    </div>
  )
}

function RouteError() {
  const { t } = useTranslation()
  return (
    <div className="flex min-h-dvh items-center justify-center p-6">
      <EmptyState
        title={t('common.error')}
        description={t('common.errorBody')}
        action={
          <Button size="sm" onClick={() => window.location.reload()}>
            {t('common.retry')}
          </Button>
        }
      />
    </div>
  )
}
