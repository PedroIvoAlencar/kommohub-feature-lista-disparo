import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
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

import {
  setAssignmentConfig,
  useGetAssignmentConfig,
  useListAssignees,
} from '@/api/gen/endpoints/conversations/conversations'
import type { AssignmentConfig, Assignee } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { useAccountStore } from '@/lib/account'
import { authStore } from '@/lib/auth'
import { queryClient } from '@/lib/queryClient'
import { ThemeProvider } from '@/lib/theme'
import { routeTree } from '@/routes'

vi.mock('@/api/gen/endpoints/conversations/conversations', async (original) => ({
  ...(await original<object>()),
  useGetAssignmentConfig: vi.fn(),
  useListAssignees: vi.fn(),
  setAssignmentConfig: vi.fn(),
}))

const configMock = useGetAssignmentConfig as unknown as Mock
const pessoasMock = useListAssignees as unknown as Mock
const salvarMock = setAssignmentConfig as unknown as Mock

const PESSOAS: Assignee[] = [
  { user_id: 'dono', name: 'Dono da Agência', role: 'admin', open_leads: 0 },
  { user_id: 'ana', name: 'Ana', role: 'operator', open_leads: 4 },
  { user_id: 'carla', name: 'Carla', role: 'operator', open_leads: 3 },
]

function resposta<T>(data: T) {
  return {
    data: { data, status: 200, headers: new Headers() },
    isPending: false,
    isLoading: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
  }
}

function comConfig(extra: Partial<AssignmentConfig>) {
  configMock.mockReturnValue(
    resposta<AssignmentConfig>({
      enabled: true,
      on_create: true,
      on_handoff: true,
      ...extra,
    }),
  )
}

async function abrirDistribuicao() {
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({
      initialEntries: ['/configuracoes?secao=distribuicao'],
    }),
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
}

const interruptor = (nome: string) =>
  screen.findByRole('switch', { name: `${nome} no rodízio` })

beforeEach(() => {
  authStore.set({ accessToken: 'test', expiresAt: Date.now() + 60_000 })
  useAccountStore.setState({ currentAccountId: 'conta-1' })
  pessoasMock.mockReturnValue(resposta({ items: PESSOAS }))
  salvarMock.mockResolvedValue({ data: {}, status: 200, headers: new Headers() })
})

afterEach(() => {
  authStore.clear()
  queryClient.clear()
  vi.clearAllMocks()
})

// Quem entra no rodízio é escolha da conta: o dono da agência é admin e não
// atende, e antes não havia como tirá-lo da fila sem rebaixá-lo a leitor.
describe('Configurações › Distribuição — quem entra no rodízio', () => {
  it('tirar alguém salva a lista de quem fica, na ordem da fila', async () => {
    comConfig({}) // sem lista: todos no rodízio
    await abrirDistribuicao()

    await userEvent.click(await interruptor('Dono da Agência'))

    await waitFor(() => expect(salvarMock).toHaveBeenCalled())
    expect(salvarMock.mock.calls.at(-1)?.[1]).toMatchObject({
      enabled: true,
      participants: ['ana', 'carla'],
    })
  })

  it('pôr todos de volta manda sem a lista — quem entrar depois também recebe', async () => {
    comConfig({ participants: ['ana', 'carla'] })
    await abrirDistribuicao()

    expect(await interruptor('Dono da Agência')).not.toBeChecked()
    await userEvent.click(await interruptor('Dono da Agência'))

    await waitFor(() => expect(salvarMock).toHaveBeenCalled())
    expect(salvarMock.mock.calls.at(-1)?.[1]).not.toHaveProperty('participants')
  })

  it('ligar e desligar um momento não apaga a lista escolhida', async () => {
    comConfig({ participants: ['ana'] })
    await abrirDistribuicao()

    await userEvent.click(
      await screen.findByRole('switch', {
        name: /Quando a conversa começa|conversa nasce|criada/i,
      }),
    )

    await waitFor(() => expect(salvarMock).toHaveBeenCalled())
    expect(salvarMock.mock.calls.at(-1)?.[1]).toMatchObject({
      participants: ['ana'],
    })
  })

  it('a última pessoa do rodízio não pode sair', async () => {
    comConfig({ participants: ['carla'] })
    await abrirDistribuicao()

    expect(await interruptor('Carla')).toBeDisabled()
    expect(await interruptor('Ana')).toBeEnabled()
  })
})
