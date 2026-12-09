import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import {
  connectIntegration,
  disconnectIntegrationAccount,
  setIntegrationApp,
  syncIntegrationAccount,
  updateIntegrationAccount,
  useGetIntegrationApp,
  useListIntegrationAccounts,
} from '@/api/gen/endpoints/integrations/integrations'
import type { IntegrationAccount, IntegrationApp } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { queryClient } from '@/lib/queryClient'
import type { AbaDaIntegracao } from '@/routes/search'

import { SecaoOLX } from './olx'

vi.mock('@/api/gen/endpoints/integrations/integrations', () => ({
  useGetIntegrationApp: vi.fn(),
  useListIntegrationAccounts: vi.fn(),
  setIntegrationApp: vi.fn(),
  connectIntegration: vi.fn(),
  updateIntegrationAccount: vi.fn(),
  disconnectIntegrationAccount: vi.fn(),
  syncIntegrationAccount: vi.fn(),
  getGetIntegrationAppQueryKey: (a: string, s: string) => [`/accounts/${a}/integrations/${s}/app`],
  getListIntegrationAccountsQueryKey: (a: string, s: string) => [`/accounts/${a}/integrations/${s}/accounts`],
  getListIntegrationsQueryKey: (a: string) => [`/accounts/${a}/integrations`],
}))
vi.mock('@/lib/permissoes', () => ({ usePodeAjustarEnvios: vi.fn() }))

const lerApp = useGetIntegrationApp as unknown as Mock
const lerContas = useListIntegrationAccounts as unknown as Mock
const gravarApp = setIntegrationApp as unknown as Mock
const conectar = connectIntegration as unknown as Mock
const ajustar = updateIntegrationAccount as unknown as Mock
const desconectar = disconnectIntegrationAccount as unknown as Mock
const conferir = syncIntegrationAccount as unknown as Mock
const podeEditar = usePodeAjustarEnvios as unknown as Mock

const APP: IntegrationApp = {
  configured: false,
  redirect_uri: 'https://painel.teste/integracao-olx/oauth/retorno',
  notifications_url: '',
}

const LOJA: IntegrationAccount = {
  id: 'olx-1',
  external_id: 'olx-0f1e2d3c4b5a6978',
  username: 'loja@terranobre.com.br',
  name: 'Terra Nobre Imóveis',
  status: 'active',
  ai_enabled: false,
  ai_public_enabled: false,
  source_label: 'OLX',
  lead_from_orders: false,
  use_as_catalog: false,
  connected_at: '2026-10-16T10:00:00Z',
  pending: 3,
  failures: 0,
}

const trocouDeAba = vi.fn()

/** A página guarda a aba na URL; aqui, um estado faz esse papel. */
function ComAba({ volta }: { volta?: { conectado?: boolean; erro?: string } }) {
  const [aba, setAba] = useState<AbaDaIntegracao | undefined>()
  return (
    <SecaoOLX
      accountId="conta-1"
      volta={volta}
      aba={aba}
      onAba={(a) => {
        trocouDeAba(a)
        setAba(a)
      }}
    />
  )
}

function montar(app: IntegrationApp, contas: IntegrationAccount[] = [], volta?: { conectado?: boolean; erro?: string }) {
  lerApp.mockReturnValue({ data: { data: app, status: 200 }, isError: false })
  lerContas.mockReturnValue({ data: { data: contas, status: 200 } })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <ComAba volta={volta} />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

const irPara = vi.fn()

beforeEach(() => {
  podeEditar.mockReturnValue(true)
  gravarApp.mockResolvedValue({ data: APP, status: 200 })
  ajustar.mockResolvedValue({ data: LOJA, status: 200 })
  desconectar.mockResolvedValue({ status: 204 })
  conferir.mockResolvedValue({ status: 202 })
  conectar.mockResolvedValue({ data: { authorize_url: 'https://auth.olx.com.br/oauth?client_id=kh' }, status: 200 })
  Object.defineProperty(window, 'location', { configurable: true, value: { ...window.location, assign: irPara } })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('OLX nas integrações', () => {
  it('sem app salvo, abre no pedido do app por e-mail, com a URL de retorno para copiar', async () => {
    const usuario = userEvent.setup()
    montar(APP)

    expect(screen.getByRole('tab', { name: 'App da OLX' })).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByText(/suporteintegrador@olxbr\.com/)).toBeInTheDocument()
    expect(screen.getByLabelText('URL de retorno')).toHaveValue(APP.redirect_uri)
    // A OLX não tem URL de notificações por app: os webhooks são por conta.
    expect(screen.queryByLabelText('URL de notificações')).not.toBeInTheDocument()

    await usuario.type(screen.getByLabelText('client_id'), 'kommohub-cliente')
    await usuario.type(screen.getByLabelText('client_secret'), 'segredo')
    await usuario.click(screen.getByRole('button', { name: 'Salvar app' }))
    await waitFor(() => expect(gravarApp).toHaveBeenCalledWith('conta-1', 'olx', { client_id: 'kommohub-cliente', client_secret: 'segredo' }))
    await waitFor(() => expect(trocouDeAba).toHaveBeenLastCalledWith('contas'))
  })

  it('conectar leva o navegador à autorização da OLX', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, client_id: 'kh' })

    expect(screen.getByText('Nenhuma conta da OLX conectada ainda.')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Conectar OLX' }))
    await waitFor(() => expect(irPara).toHaveBeenCalledWith('https://auth.olx.com.br/oauth?client_id=kh'))
    expect(conectar).toHaveBeenCalledWith('conta-1', 'olx')
  })

  it('a volta diz o que aconteceu — inclusive o anunciante já conectado em outra conta', () => {
    const { unmount } = montar(APP, [], { conectado: true })
    expect(screen.getByRole('status')).toHaveTextContent('OLX conectada.')
    unmount()

    montar(APP, [], { erro: 'vendedor_em_outra_conta' })
    expect(screen.getByRole('alert')).toHaveTextContent('já está conectada em outra conta do painel')
  })

  it('a conta mostra o anunciante, o que chegou e o webhook que a OLX recusou', async () => {
    const usuario = userEvent.setup()
    const recusa = 'A OLX não ativou os avisos de status dos anúncios (só valem para anúncios importados).'
    montar({ ...APP, configured: true, client_id: 'kh' }, [{ ...LOJA, status_reason: recusa }])

    expect(screen.getByText('Terra Nobre Imóveis')).toBeInTheDocument()
    expect(screen.getByText('loja@terranobre.com.br')).toBeInTheDocument()
    expect(screen.getByText('3 entregas guardadas esperando processamento')).toBeInTheDocument()
    expect(screen.getByText(recusa)).toBeInTheDocument()

    await usuario.click(screen.getByRole('button', { name: 'Conferir os webhooks na OLX' }))
    await waitFor(() => expect(conferir).toHaveBeenCalledWith('conta-1', 'olx', 'olx-1'))
  })

  it('desconectar pede confirmação', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, client_id: 'kh' }, [LOJA])

    await usuario.click(screen.getByRole('button', { name: 'Desconectar' }))
    expect(desconectar).not.toHaveBeenCalled()
    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText('Desconectar a conta Terra Nobre Imóveis da OLX?')).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Desconectar' }))
    await waitFor(() => expect(desconectar).toHaveBeenCalledWith('conta-1', 'olx', 'olx-1'))
  })

  it('conta expirada explica como voltar e não oferece conferir', () => {
    montar({ ...APP, configured: true, client_id: 'kh' }, [{ ...LOJA, status: 'expired', status_reason: 'A OLX não aceitou mais o acesso a esta conta.' }])

    expect(screen.getByText('Expirada')).toBeInTheDocument()
    expect(screen.getByText('A OLX não aceitou mais o acesso a esta conta.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Conferir os webhooks na OLX' })).not.toBeInTheDocument()
  })

  it('quem só lê vê a configuração, sem conectar nem mexer', async () => {
    const usuario = userEvent.setup()
    podeEditar.mockReturnValue(false)
    montar({ ...APP, configured: true, client_id: 'kh' }, [LOJA])

    expect(screen.queryByRole('button', { name: /Conectar/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Desconectar' })).not.toBeInTheDocument()
    await usuario.click(screen.getByRole('tab', { name: 'App da OLX' }))
    expect(screen.queryByRole('button', { name: 'Salvar app' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('client_id')).toBeDisabled()
  })
})
