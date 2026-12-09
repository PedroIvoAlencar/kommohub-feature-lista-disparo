import { createRoute, createRouter, redirect } from '@tanstack/react-router'

import { queryClient } from '@/lib/queryClient'
import { agenteRoute } from '@/routes/agente'
import { automacoesRoute } from '@/routes/automacoes'
import { cadastroRoute } from '@/routes/cadastro'
import { camposRoute } from '@/routes/campos'
import { configuracoesRoute } from '@/routes/configuracoes'
import { conectarRoute, contasRoute } from '@/routes/contas'
import { conversasRoute } from '@/routes/conversas'
import { dashboardRoute } from '@/routes/dashboard'
import { followupsRoute } from '@/routes/followups'
import { funisRoute } from '@/routes/funis'
import { importacaoRoute, importacoesRoute } from '@/routes/importacoes'
import { integracoesRoute } from '@/routes/integracoes'
import { contatosRoute, leadsRoute } from '@/routes/leads'
import { listaDisparoRoute } from '@/routes/lista-disparo'
import { loginRoute } from '@/routes/login'
import { notificacoesRoute } from '@/routes/notificacoes'
import { panelRoute } from '@/routes/panel'
import { resumosRoute } from '@/routes/resumos'
import { rootRoute } from '@/routes/root'

/** `/` cai no dashboard, como no v1. */
const indexRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/',
  beforeLoad: () => {
    throw redirect({ to: '/dashboard' })
  },
})

/**
 * As 14 telas do v1, sob o layout `_panel`. A ordem espelha a sidebar.
 */
export const routeTree = rootRoute.addChildren([
  loginRoute,
  cadastroRoute,
  panelRoute.addChildren([
    indexRoute,
    // Grupo GERAL
    dashboardRoute,
    contasRoute,
    conectarRoute,
    // Grupo "Conta · {nome}"
    funisRoute,
    importacoesRoute,
    importacaoRoute,
    camposRoute,
    leadsRoute,
    listaDisparoRoute, // <-- ADICIONADO AQUI
    contatosRoute,
    automacoesRoute,
    agenteRoute,
    followupsRoute,
    conversasRoute,
    resumosRoute,
    notificacoesRoute,
    integracoesRoute,
    configuracoesRoute,
  ]),
])

export const router = createRouter({
  routeTree,
  context: { queryClient },
  // Pré-carrega no hover/foco: navegação instantânea sem prefetch agressivo.
  defaultPreload: 'intent',
  defaultPreloadStaleTime: 0,
  scrollRestoration: true,
})

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}