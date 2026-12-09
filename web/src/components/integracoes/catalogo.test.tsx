import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import { disableIntegration, enableIntegration } from '@/api/gen/endpoints/integrations/integrations'
import type { Integration } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'

import { CatalogoDeIntegracoes } from './catalogo'

vi.mock('@/api/gen/endpoints/integrations/integrations', () => ({
  enableIntegration: vi.fn(),
  disableIntegration: vi.fn(),
  getListIntegrationsQueryKey: (a: string) => [`/accounts/${a}/integrations`],
  getListIntegrationAccountsQueryKey: (a: string, s: string) => [`/accounts/${a}/integrations/${s}/accounts`],
}))

const ligar = enableIntegration as unknown as Mock
const desligar = disableIntegration as unknown as Mock

const ML: Integration = {
  slug: 'mercadolivre',
  name: 'Mercado Livre',
  description: 'Perguntas, pós-venda, vendas e anúncios.',
  available: true,
  enabled: false,
  connected_accounts: 0,
  capabilities: { channel: true, leads: true, catalog: true },
}

const onAbrir = vi.fn()

function montar(integracoes: Integration[], { ehAdmin = true }: { ehAdmin?: boolean } = {}) {
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <CatalogoDeIntegracoes accountId="conta-1" integracoes={integracoes} ehAdmin={ehAdmin} onAbrir={onAbrir} />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  ligar.mockResolvedValue({ status: 204 })
  desligar.mockResolvedValue({ status: 204 })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('catálogo de integrações', () => {
  it('o administrador adiciona, e a tela da integração abre', async () => {
    const usuario = userEvent.setup()
    montar([ML])

    expect(screen.getByText('Conversas')).toBeInTheDocument()
    expect(screen.getByText('Leads')).toBeInTheDocument()
    expect(screen.getByText('Catálogo')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Adicionar' }))
    await waitFor(() => expect(ligar).toHaveBeenCalledWith('conta-1', 'mercadolivre'))
    await waitFor(() => expect(onAbrir).toHaveBeenCalledWith('mercadolivre'))
  })

  it('ligada, mostra quantas contas estão conectadas e configurar abre o modal', async () => {
    const usuario = userEvent.setup()
    const { unmount } = montar([{ ...ML, enabled: true, connected_accounts: 2 }])

    expect(screen.getByText('Ativa')).toBeInTheDocument()
    expect(screen.getByText('2 contas conectadas')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Configurar' }))
    expect(onAbrir).toHaveBeenLastCalledWith('mercadolivre')
    unmount()

    montar([{ ...ML, enabled: true, connected_accounts: 1 }])
    expect(screen.getByText('1 conta conectada')).toBeInTheDocument()
  })

  it('remover pede confirmação antes de desligar (lacuna 15)', async () => {
    const usuario = userEvent.setup()
    montar([{ ...ML, enabled: true, connected_accounts: 1 }])

    await usuario.click(screen.getByRole('button', { name: 'Remover integração' }))
    expect(desligar).not.toHaveBeenCalled()
    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText('Remover a integração Mercado Livre?')).toBeInTheDocument()
    expect(within(dialogo).getByText(/As conversas que a integração trouxe continuam no painel/)).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Remover integração' }))
    await waitFor(() => expect(desligar).toHaveBeenCalledWith('conta-1', 'mercadolivre'))
    await waitFor(() => expect(onAbrir).toHaveBeenLastCalledWith(undefined))
  })

  it('quem não é administrador não adiciona nem remove', () => {
    const { unmount } = montar([ML], { ehAdmin: false })
    expect(screen.queryByRole('button', { name: 'Adicionar' })).not.toBeInTheDocument()
    expect(screen.getByText('Só o administrador da conta adiciona ou remove integrações.')).toBeInTheDocument()
    unmount()

    montar([{ ...ML, enabled: true }], { ehAdmin: false })
    expect(screen.getByRole('button', { name: 'Configurar' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remover integração' })).not.toBeInTheDocument()
  })

  it('serviço fora do ar aparece no card', () => {
    montar([{ ...ML, enabled: true, available: false }])
    expect(screen.getByText(/O serviço desta integração não respondeu agora/)).toBeInTheDocument()
  })
})
