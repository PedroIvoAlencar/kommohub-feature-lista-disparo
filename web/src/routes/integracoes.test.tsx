import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import {
  useGetIntegrationApp,
  useListIntegrationAccounts,
  useListIntegrations,
} from '@/api/gen/endpoints/integrations/integrations'
import type { Account, Integration, IntegrationApp } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { authStore } from '@/lib/auth'
import { queryClient } from '@/lib/queryClient'
import { ThemeProvider } from '@/lib/theme'
import { routeTree } from '@/routes'

vi.mock('@/api/gen/endpoints/accounts/accounts', () => ({
  useListAccounts: vi.fn(),
  useGetMyPermissions: vi.fn(() => ({ data: undefined })),
  deleteAccount: vi.fn(),
  getListAccountsQueryKey: () => ['/accounts'],
}))
vi.mock('@/api/gen/endpoints/integrations/integrations', async (original) => ({
  ...(await original<object>()),
  useListIntegrations: vi.fn(),
  useGetIntegrationApp: vi.fn(),
  useListIntegrationAccounts: vi.fn(),
}))
vi.mock('@/api/gen/endpoints/pipelines/pipelines', async (original) => ({
  ...(await original<object>()),
  useListAllStages: vi.fn(() => ({ data: undefined })),
  useListPipelines: vi.fn(() => ({ data: undefined })),
}))

const contasMock = useListAccounts as unknown as Mock
const integracoesMock = useListIntegrations as unknown as Mock
const appMock = useGetIntegrationApp as unknown as Mock
const contasMLMock = useListIntegrationAccounts as unknown as Mock

const CONTA: Account = {
  id: 'acc-1',
  name: 'Loja',
  mode: 'solo',
  kommo_status: 'not_configured',
  role: 'admin',
  created_at: '2026-09-01T12:00:00Z',
}

const ML: Integration = {
  slug: 'mercadolivre',
  name: 'Mercado Livre',
  description: 'Perguntas, pós-venda, vendas e anúncios no painel.',
  available: true,
  enabled: true,
  connected_accounts: 0,
  capabilities: { channel: true, leads: true, catalog: true },
}

const APP: IntegrationApp = {
  configured: true,
  client_id: '123',
  redirect_uri: 'https://painel.teste/integracao-mercadolivre/oauth/retorno',
  notifications_url: 'https://painel.teste/integracao-mercadolivre/notificacoes/acc-1',
}

async function renderizar(rota: string) {
  authStore.set({ accessToken: 't', expiresAt: Date.now() + 60_000 } as never)
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [rota] }),
    context: { queryClient },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ThemeProvider>
          <ToastProvider>
            <RouterProvider router={router as never} />
          </ToastProvider>
        </ThemeProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
  await waitFor(() => expect(router.state.location.pathname).toBe('/integracoes'))
  return router
}

beforeEach(() => {
  contasMock.mockReturnValue({ data: [CONTA], isPending: false })
  integracoesMock.mockReturnValue({ data: { data: [ML], status: 200 }, isPending: false, isError: false })
  appMock.mockReturnValue({ data: { data: APP, status: 200 }, isError: false })
  contasMLMock.mockReturnValue({ data: { data: [], status: 200 } })
})

afterEach(() => {
  authStore.clear()
  queryClient.clear()
  vi.clearAllMocks()
})

describe('/integracoes — a configuração abre num modal', () => {
  it('a página é só o catálogo; configurar abre o modal e a aba vai para a URL', async () => {
    const usuario = userEvent.setup()
    const router = await renderizar('/integracoes')

    expect(await screen.findByRole('button', { name: 'Configurar' })).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await usuario.click(screen.getByRole('button', { name: 'Configurar' }))
    const modal = await screen.findByRole('dialog', { name: 'Mercado Livre' })
    expect(router.state.location.search).toEqual({ integracao: 'mercadolivre' })
    expect(within(modal).getByRole('tab', { name: 'Contas' })).toHaveAttribute('aria-selected', 'true')

    await usuario.click(within(modal).getByRole('tab', { name: 'App do Mercado Livre' }))
    await waitFor(() => expect(router.state.location.search).toEqual({ integracao: 'mercadolivre', aba: 'app' }))
    expect(within(modal).getByLabelText('URL de redirecionamento')).toHaveValue(APP.redirect_uri)
  })

  it('a volta da autorização abre o modal com o aviso, e fechar limpa a URL', async () => {
    const usuario = userEvent.setup()
    const router = await renderizar('/integracoes?integracao=mercadolivre&conectado=1')

    const modal = await screen.findByRole('dialog', { name: 'Mercado Livre' })
    expect(within(modal).getByRole('status')).toHaveTextContent('Mercado Livre conectado.')

    await usuario.click(within(modal).getByRole('button', { name: 'Fechar' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(router.state.location.search).toEqual({})
  })

  it('integração desligada na conta não abre modal pela URL', async () => {
    integracoesMock.mockReturnValue({ data: { data: [{ ...ML, enabled: false }], status: 200 }, isPending: false, isError: false })
    await renderizar('/integracoes?integracao=mercadolivre')

    expect(await screen.findByRole('button', { name: 'Adicionar' })).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
