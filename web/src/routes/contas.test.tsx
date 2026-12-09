import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, within } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from 'vitest'

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import { useGetMyPermissions } from '@/api/gen/endpoints/auth/auth'
import type { Account, PermissionsResponse, Role } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { authStore } from '@/lib/auth'
import { queryClient } from '@/lib/queryClient'
import { ThemeProvider } from '@/lib/theme'
import { routeTree } from '@/routes'

vi.mock('@/api/gen/endpoints/accounts/accounts', () => ({
  useListAccounts: vi.fn(),
  deleteAccount: vi.fn(),
  getListAccountsQueryKey: () => ['/accounts'],
}))

vi.mock('@/api/gen/endpoints/auth/auth', () => ({
  useGetMyPermissions: vi.fn(),
}))

const contasMock = useListAccounts as unknown as Mock
const permissoesMock = useGetMyPermissions as unknown as Mock

const CONTA: Account = {
  id: 'conta-1',
  name: 'Clínica Vetor',
  subdomain: 'clinicavetor',
  mode: 'kommo',
  role: 'operator',
  kommo_status: 'ok',
  whatsapp_status: 'waiting',
  agent_active: true,
  conversations_count: 137,
  color: '#4F46E5',
  initials: 'CV',
  last_sync_at: new Date(Date.now() - 5 * 60_000).toISOString(),
  created_at: '2026-01-10T12:00:00Z',
}

/** Resposta de sucesso no formato que o orval devolve: `{data, status}`. */
function respostaOk<T>(data: T) {
  return {
    data: { data, status: 200, headers: new Headers() },
    isPending: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
  }
}

function permissoesCom(role: Role): PermissionsResponse {
  return {
    user_id: '00000000-0000-0000-0000-0000000000aa',
    name: 'Ana Prova',
    email: 'ana@agencia.dev',
    is_super_admin: false,
    accounts: [
      {
        account_id: CONTA.id,
        account_name: CONTA.name,
        role,
        permissions:
          role === 'admin' ? ['accounts:delete'] : ['conversations:read'],
      },
    ],
  }
}

async function renderContas() {
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: ['/contas'] }),
  })

  await router.load()

  render(
    <I18nextProvider i18n={i18n}>
      <ThemeProvider>
        <QueryClientProvider client={queryClient}>
          <ToastProvider>
            <RouterProvider router={router} />
          </ToastProvider>
        </QueryClientProvider>
      </ThemeProvider>
    </I18nextProvider>,
  )

  return router
}

beforeEach(() => {
  authStore.set({ accessToken: 'test', expiresAt: Date.now() + 60_000 })
  contasMock.mockReturnValue(respostaOk([CONTA]))
  permissoesMock.mockReturnValue(respostaOk(permissoesCom('operator')))
})

afterEach(() => {
  authStore.clear()
  queryClient.clear()
  vi.clearAllMocks()
})

describe('/contas — permissões (lacuna 24)', () => {
  it('não oferece o botão de excluir para quem não é admin', async () => {
    await renderContas()

    // A conta está na tabela: o que falta é o botão, não a linha. (O nome
    // também aparece no seletor de contas da barra lateral — por isso a busca
    // é escopada à tabela.)
    const tabela = await screen.findByRole('table')
    expect(within(tabela).getByText('Clínica Vetor')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /excluir a conta/i }),
    ).not.toBeInTheDocument()
  })

  it('oferece o botão de excluir para admin', async () => {
    permissoesMock.mockReturnValue(respostaOk(permissoesCom('admin')))

    await renderContas()

    expect(
      await screen.findByRole('button', {
        name: 'Excluir a conta Clínica Vetor',
      }),
    ).toBeInTheDocument()
  })

  it('esconde o botão enquanto /me/permissions não respondeu', async () => {
    permissoesMock.mockReturnValue({
      data: undefined,
      isPending: true,
      isError: false,
      error: null,
      refetch: vi.fn(),
    })

    await renderContas()

    const tabela = await screen.findByRole('table')
    expect(within(tabela).getByText('Clínica Vetor')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /excluir a conta/i }),
    ).not.toBeInTheDocument()
  })
})

describe('/contas — colunas (lacuna 05)', () => {
  it('cada coluna mostra o que o cabeçalho promete', async () => {
    await renderContas()

    const tabela = await screen.findByRole('table')
    const linha = within(tabela).getByText('Clínica Vetor').closest('tr')
    expect(linha).not.toBeNull()

    // Kommo mostra o status do Kommo — não o papel do usuário, como na v1.
    expect(linha).toHaveTextContent('Conectado')
    expect(linha).toHaveTextContent('Aguardando leitura')
    // IA ligada, contagem de conversas e subdomínio: nada de `—`.
    expect(linha).toHaveTextContent('Ligada')
    expect(linha).toHaveTextContent('137')
    expect(linha).toHaveTextContent('clinicavetor')
    expect(linha).not.toHaveTextContent('operator')
  })
})
