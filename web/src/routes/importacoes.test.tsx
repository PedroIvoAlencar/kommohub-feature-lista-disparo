import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import {
  executeLeadImport,
  setLeadImportMapping,
  useGetLeadImport,
} from '@/api/gen/endpoints/lead-imports/lead-imports'
import type { Account, ImportPreview, LeadImport } from '@/api/gen/model'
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

vi.mock('@/api/gen/endpoints/lead-imports/lead-imports', () => ({
  useGetLeadImport: vi.fn(),
  useListLeadImports: vi.fn(() => ({ data: { items: [] }, isPending: false })),
  useListLeadImportRows: vi.fn(() => ({ data: undefined, isPending: false })),
  setLeadImportMapping: vi.fn(),
  executeLeadImport: vi.fn(),
  cancelLeadImport: vi.fn(),
  deleteLeadImport: vi.fn(),
  reparseLeadImport: vi.fn(),
  uploadLeadImport: vi.fn(),
  getGetLeadImportQueryKey: (a: string, i: string) => [`/accounts/${a}/lead-imports/${i}`],
  getListLeadImportsQueryKey: (a: string) => [`/accounts/${a}/lead-imports`],
  getListLeadImportRowsQueryKey: (a: string, i: string) => [`/accounts/${a}/lead-imports/${i}/rows`],
  getGetLeadImportReportUrl: (a: string, i: string) => `/accounts/${a}/lead-imports/${i}/report`,
}))

// Catálogo da conta: um campo de ficha, sem funis, ninguém elegível, um número.
vi.mock('@/api/gen/endpoints/fields/fields', async (original) => ({
  ...(await original<object>()),
  useListFields: vi.fn(() => ({
    data: [{ id: 'campo-1', name: 'Tipo de imóvel', entity: 'lead', field_type: 'select' }],
    isPending: false,
  })),
}))
vi.mock('@/api/gen/endpoints/pipelines/pipelines', async (original) => ({
  ...(await original<object>()),
  useListAllStages: vi.fn(() => ({ data: [], isPending: false })),
  useListPipelines: vi.fn(() => ({ data: [], isPending: false })),
}))
vi.mock('@/api/gen/endpoints/whatsapp/whatsapp', async (original) => ({
  ...(await original<object>()),
  useListWhatsappNumbers: vi.fn(() => ({ data: [], isPending: false })),
}))

const contasMock = useListAccounts as unknown as Mock
const importacaoMock = useGetLeadImport as unknown as Mock
const mapearMock = setLeadImportMapping as unknown as Mock
const executarMock = executeLeadImport as unknown as Mock

function conta(role: Account['role']): Account {
  return { id: 'acc-1', name: 'Sonhar', mode: 'solo', kommo_status: 'not_configured', role, created_at: '2026-09-01T12:00:00Z' }
}

const RASCUNHO: LeadImport = {
  id: 'imp-1',
  status: 'draft',
  file_name: 'leads-setembro.csv',
  encoding: 'windows-1252',
  delimiter: 'semicolon',
  header_row: 1,
  total_rows: 3,
  columns: [
    { index: 0, header: 'Nome', samples: ['Ana'], fill_rate: 1, suggestion: { target: { kind: 'name' }, confidence: 'high', reason: 'pelo nome da coluna' } },
    { index: 1, header: 'Celular', samples: ['(83) 98888-7777'], fill_rate: 1, suggestion: { target: { kind: 'phone' }, confidence: 'high', reason: 'pelo nome e pelo conteúdo' } },
    { index: 2, header: 'Imóvel', samples: ['Casa'], fill_rate: 0.5, suggestion: { target: { kind: 'field', field_id: 'campo-1' }, confidence: 'medium', reason: 'parecido com um campo' } },
  ],
  mapping: [],
  options: {},
  warnings: [],
  counters: { processed: 0, created: 0, updated: 0, skipped: 0, failed: 0 },
  created_at: '2026-09-24T12:00:00Z',
}

const PREVIA: ImportPreview = {
  import: { ...RASCUNHO, status: 'validated', plan_hash: 'plano-1' },
  counts: { rows: 3, to_create: 2, to_update: 1, invalid: 0, skipped: 0, duplicates_in_file: 0, linked_to_kommo: 0 },
  unknown_values: [],
  field_issues: [],
  sample: [],
}

// O hook devolve a importação "do servidor"; as funções de escrita a trocam,
// como o servidor trocaria.
let noServidor: LeadImport = RASCUNHO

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
  await waitFor(() => expect(router.state.location.pathname).toBe(rota.split('?')[0]))
  return router
}

beforeEach(() => {
  noServidor = RASCUNHO
  contasMock.mockReturnValue({ data: [conta('admin')], isPending: false })
  importacaoMock.mockImplementation(() => ({ data: noServidor, isPending: false, isError: false }))
  mapearMock.mockImplementation(async () => {
    noServidor = PREVIA.import
    return PREVIA
  })
  executarMock.mockImplementation(async () => {
    noServidor = { ...PREVIA.import, status: 'running', counters: { ...RASCUNHO.counters, processed: 1 } }
    return noServidor
  })
})

afterEach(() => {
  authStore.clear()
  queryClient.clear()
  vi.clearAllMocks()
})

describe('/importacoes/$importId — do mapeamento à execução', () => {
  it('confirma as colunas sugeridas, mostra a prévia e executa com o plano DELA', async () => {
    const usuario = userEvent.setup()
    await renderizar('/importacoes/imp-1')

    expect(await screen.findByText('Celular')).toBeInTheDocument()
    expect(screen.getByText('(83) 98888-7777')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Continuar' }))

    // O mapeamento vai como o contrato fala: índice da coluna + destino.
    expect(mapearMock).toHaveBeenCalledWith('acc-1', 'imp-1', {
      mapping: [
        { column_index: 0, target: { kind: 'name' } },
        { column_index: 1, target: { kind: 'phone' } },
        { column_index: 2, target: { kind: 'field', field_id: 'campo-1' } },
      ],
      options: {},
    })

    // Revisão: os números antes de acontecer, e nada executado ainda.
    expect(await screen.findByText('leads novos')).toBeInTheDocument()
    expect(executarMock).not.toHaveBeenCalled()

    await usuario.click(screen.getByRole('button', { name: 'Importar 3 leads' }))
    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText('Importar 3 leads?')).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Importar 3 leads' }))

    await waitFor(() => expect(executarMock).toHaveBeenCalledWith('acc-1', 'imp-1', { plan_hash: 'plano-1' }))
    // Rodando: o resultado aparece com o andamento e o jeito de parar.
    expect(await screen.findByRole('progressbar')).toHaveAttribute('aria-valuenow', '33')
    expect(screen.getByRole('button', { name: 'Cancelar importação' })).toBeInTheDocument()
  })

  it('a lista declarada autorizada vai nas opções, e a prévia precisa ser refeita antes de importar', async () => {
    const usuario = userEvent.setup()
    await renderizar('/importacoes/imp-1')

    await usuario.click(await screen.findByRole('button', { name: 'Continuar' }))
    await screen.findByText('leads novos')
    await usuario.click(
      screen.getByRole('switch', { name: 'As pessoas desta lista autorizaram receber mensagens pelo WhatsApp' }),
    )
    expect(screen.getByRole('button', { name: 'Importar 3 leads' })).toBeDisabled()
    await usuario.click(screen.getByRole('button', { name: 'Atualizar prévia' }))

    await waitFor(() =>
      expect(mapearMock).toHaveBeenLastCalledWith('acc-1', 'imp-1', expect.objectContaining({ options: { contacts_opted_in: true } })),
    )
  })

  it('sem coluna de telefone, não deixa seguir e diz por quê', async () => {
    noServidor = {
      ...RASCUNHO,
      columns: RASCUNHO.columns.map((c) => (c.index === 1 ? { ...c, suggestion: undefined } : c)),
    }
    await renderizar('/importacoes/imp-1')

    expect(await screen.findByText(/Escolha a coluna do telefone/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continuar' })).toBeDisabled()
    expect(mapearMock).not.toHaveBeenCalled()
  })

  it('importação que já rodou abre direto no resultado, sem passo de edição', async () => {
    noServidor = { ...PREVIA.import, status: 'done', counters: { processed: 3, created: 2, updated: 1, skipped: 0, failed: 0 } }
    await renderizar('/importacoes/imp-1?passo=colunas')

    expect(await screen.findByRole('link', { name: 'Ver no quadro' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Continuar' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Descartar' })).not.toBeInTheDocument()
  })
})

describe('/importacoes — quem pode importar', () => {
  it('quem só lê a conta não vê onde soltar o arquivo', async () => {
    contasMock.mockReturnValue({ data: [conta('viewer')], isPending: false })
    await renderizar('/importacoes')

    expect(await screen.findByText('Você só pode ver esta conta')).toBeInTheDocument()
    expect(screen.queryByText(/Solte o arquivo aqui/)).not.toBeInTheDocument()
  })

  it('operador vê onde soltar o arquivo', async () => {
    contasMock.mockReturnValue({ data: [conta('operator')], isPending: false })
    await renderizar('/importacoes')

    expect(await screen.findByText(/Solte o arquivo aqui/)).toBeInTheDocument()
  })
})
