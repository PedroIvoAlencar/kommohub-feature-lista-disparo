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
  createContact,
  useListContacts,
} from '@/api/gen/endpoints/contacts/contacts'
import {
  createLead,
  updateLead,
  useGetLead,
  useListLeads,
} from '@/api/gen/endpoints/leads/leads'
import type { Account, Contact, Lead, LeadDetail } from '@/api/gen/model'
import { ApiError } from '@/api/http'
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
vi.mock('@/api/gen/endpoints/leads/leads', () => ({
  useListLeads: vi.fn(),
  useGetLead: vi.fn(() => ({ data: undefined, isPending: false })),
  createLead: vi.fn(),
  updateLead: vi.fn(),
  getListLeadsQueryKey: (a: string) => [`/accounts/${a}/leads`],
  getGetLeadQueryKey: (a: string, id: string) => [`/accounts/${a}/leads/${id}`],
}))
vi.mock('@/api/gen/endpoints/contacts/contacts', () => ({
  useListContacts: vi.fn(),
  useGetContact: vi.fn(() => ({ data: undefined, isPending: false })),
  createContact: vi.fn(),
  updateContact: vi.fn(),
  getListContactsQueryKey: (a: string) => [`/accounts/${a}/contacts`],
  getGetContactQueryKey: (a: string, id: string) => [`/accounts/${a}/contacts/${id}`],
}))
// Catálogo da conta: sem campos, sem funis, ninguém elegível.
vi.mock('@/api/gen/endpoints/fields/fields', async (original) => ({
  ...(await original<object>()),
  useListFields: vi.fn(() => ({ data: [], isPending: false })),
}))
vi.mock('@/api/gen/endpoints/pipelines/pipelines', async (original) => ({
  ...(await original<object>()),
  useListAllStages: vi.fn(() => ({ data: [], isPending: false })),
  useListPipelines: vi.fn(() => ({ data: [], isPending: false })),
}))
vi.mock('@/api/gen/endpoints/conversations/conversations', async (original) => ({
  ...(await original<object>()),
  useListAssignees: vi.fn(() => ({ data: { items: [] }, isPending: false })),
}))

const listaLeads = useListLeads as unknown as Mock
const listaContatos = useListContacts as unknown as Mock
const detalheLead = useGetLead as unknown as Mock
const criarLead = createLead as unknown as Mock
const editarLead = updateLead as unknown as Mock
const criarContato = createContact as unknown as Mock

function conta(role: Account['role']): Account {
  return { id: 'acc-1', name: 'Sonhar', mode: 'solo', kommo_status: 'not_configured', role, created_at: '2026-09-01T12:00:00Z' }
}

const ANA: Lead = {
  id: 'l1', name: 'Ana Souza', phone: '5531988887777', origin: 'manual',
  waiting_first_contact: true, has_messages: false, consent: 'not_authorized', stage_label: 'Proposta',
  created_at: '2026-09-25T12:00:00Z',
}

function pagina<T>(itens: T[]) {
  return { data: { items: itens, total: itens.length, page: 1, per_page: 30, has_next: false }, isPending: false, error: null }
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
  await waitFor(() => expect(router.state.location.pathname).toBe(rota.split('?')[0]))
  return router
}

function ultimosParams(): Record<string, unknown> {
  return (listaLeads.mock.calls.at(-1)?.[1] ?? {}) as Record<string, unknown>
}

beforeEach(() => {
  ;(useListAccounts as unknown as Mock).mockReturnValue({ data: [conta('admin')], isPending: false })
  listaLeads.mockReturnValue(pagina([ANA]))
  listaContatos.mockReturnValue(pagina<Contact>([]))
  // clearAllMocks não desfaz o retorno: sem isso, o detalhe de um teste vaza
  // para o "novo" do seguinte e o formulário abre como edição.
  detalheLead.mockReturnValue({ data: undefined, isPending: false })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
  authStore.clear()
})

describe('Leads — o cadastro da conta', () => {
  it('lista o cadastro com a origem, o telefone legível e os filtros indo ao servidor', async () => {
    await renderizar('/leads?etapa=e1&responsavel=fila&origem=manual&q=ana')

    expect(await screen.findByText('Ana Souza')).toBeInTheDocument()
    expect(screen.getByText('Cadastro · ainda não escreveu')).toBeInTheDocument()
    expect(screen.getByText('(31) 98888-7777')).toBeInTheDocument()
    expect(ultimosParams()).toMatchObject({ q: 'ana', stage_id: 'e1', unassigned: true, origin: 'manual', page: 1 })
  })

  it('o lead do Instagram aparece sem telefone, com a origem', async () => {
    listaLeads.mockReturnValue(
      pagina([{ ...ANA, id: 'l2', name: '@maria.souza', phone: '', origin: 'instagram', waiting_first_contact: false }]),
    )
    await renderizar('/leads')

    const linha = (await screen.findByText('@maria.souza')).closest('tr')!
    expect(within(linha).getByText('Instagram')).toBeInTheDocument()
    expect(within(linha).getByText('—')).toBeInTheDocument()
  })

  it('cadastra um lead e fecha o formulário', async () => {
    const usuario = userEvent.setup()
    criarLead.mockResolvedValue({ ...ANA, fields: [] })
    const router = await renderizar('/leads')

    await usuario.click(await screen.findByRole('button', { name: 'Novo lead' }))
    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Nome'), 'Ana')
    await usuario.type(within(dialogo).getByLabelText('Telefone (WhatsApp)'), '(31) 98888-7777')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cadastrar lead' }))

    await waitFor(() => expect(criarLead).toHaveBeenCalledWith('acc-1', { phone: '(31) 98888-7777', name: 'Ana' }))
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty('novo', true))
    expect(await screen.findByText('Lead cadastrado')).toBeInTheDocument()
  })

  it('número que já é lead: diz quem é e abre o cadastro dele', async () => {
    const usuario = userEvent.setup()
    criarLead.mockRejectedValue(
      new ApiError(409, { code: 'lead_ja_existe', error: 'Este número já é um lead: Ana Souza.', details: { id: 'l1' } }),
    )
    const router = await renderizar('/leads?novo=true')

    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Telefone (WhatsApp)'), '31 8888-7777')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cadastrar lead' }))

    expect(await within(dialogo).findByText('Este número já é um lead: Ana Souza.')).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Abrir cadastro' }))
    await waitFor(() => expect(router.state.location.search).toMatchObject({ lead: 'l1' }))
  })

  it('o erro do servidor aparece embaixo do campo que ele aponta', async () => {
    const usuario = userEvent.setup()
    criarLead.mockRejectedValue(
      new ApiError(422, { code: 'cadastro_invalido', error: 'Inclua o DDD: (31) 98888-7777.', details: { phone: 'Inclua o DDD: (31) 98888-7777.' } }),
    )
    await renderizar('/leads?novo=true')

    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Telefone (WhatsApp)'), '98888-7777')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cadastrar lead' }))

    expect(await within(dialogo).findAllByText('Inclua o DDD: (31) 98888-7777.')).not.toHaveLength(0)
    expect(within(dialogo).getByLabelText('Telefone (WhatsApp)')).toHaveAttribute('aria-invalid', 'true')
  })

  it('editar manda só o que mudou', async () => {
    const usuario = userEvent.setup()
    const detalhe: LeadDetail = { ...ANA, email: 'ana@x.com.br', fields: [] }
    detalheLead.mockReturnValue({ data: detalhe, isPending: false })
    editarLead.mockResolvedValue({ ...detalhe, name: 'Ana S.' })
    await renderizar('/leads?lead=l1')

    const dialogo = await screen.findByRole('dialog')
    const nome = await within(dialogo).findByLabelText('Nome')
    await usuario.clear(nome)
    await usuario.type(nome, 'Ana S.')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Salvar' }))

    await waitFor(() => expect(editarLead).toHaveBeenCalledWith('acc-1', 'l1', { name: 'Ana S.' }))
  })

  it('cadastra com a autorização de contato marcada', async () => {
    const usuario = userEvent.setup()
    criarLead.mockResolvedValue({ ...ANA, fields: [] })
    await renderizar('/leads?novo=true')

    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Telefone (WhatsApp)'), '(31) 98888-7777')
    await usuario.click(within(dialogo).getByRole('switch', { name: 'Autorizou receber mensagens pelo WhatsApp' }))
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cadastrar lead' }))

    await waitFor(() =>
      expect(criarLead).toHaveBeenCalledWith('acc-1', { phone: '(31) 98888-7777', contact_opt_in: true }),
    )
  })

  it('retirar a autorização dada no cadastro manda só isso', async () => {
    const usuario = userEvent.setup()
    const detalhe: LeadDetail = { ...ANA, consent: 'authorized', consent_source: 'cadastro', fields: [] }
    detalheLead.mockReturnValue({ data: detalhe, isPending: false })
    editarLead.mockResolvedValue({ ...detalhe, consent: 'not_authorized', consent_source: undefined })
    await renderizar('/leads?lead=l1')

    const dialogo = await screen.findByRole('dialog')
    const caixa = within(dialogo).getByRole('switch', { name: 'Autorizou receber mensagens pelo WhatsApp' })
    expect(caixa).toBeChecked()
    await usuario.click(caixa)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Salvar' }))

    await waitFor(() => expect(editarLead).toHaveBeenCalledWith('acc-1', 'l1', { contact_opt_in: false }))
  })

  it('quem autorizou conversando não tem caixa: a autorização é a própria conversa', async () => {
    detalheLead.mockReturnValue({
      data: { ...ANA, consent: 'authorized', consent_source: 'conversa', fields: [] },
      isPending: false,
    })
    await renderizar('/leads?lead=l1')

    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText('Autorizou ao escrever para a conta.')).toBeInTheDocument()
    expect(within(dialogo).queryByRole('switch')).not.toBeInTheDocument()
  })

  it('quem pediu para parar não tem caixa: só volta escrevendo de novo', async () => {
    listaLeads.mockReturnValue(pagina([{ ...ANA, consent: 'opted_out' }]))
    detalheLead.mockReturnValue({ data: { ...ANA, consent: 'opted_out', fields: [] }, isPending: false })
    await renderizar('/leads?lead=l1')

    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText(/Pediu para parar de receber mensagens/)).toBeInTheDocument()
    expect(within(dialogo).queryByRole('switch')).not.toBeInTheDocument()
    // Na lista, o estado toma o lugar de "ainda não escreveu".
    expect(screen.getByText('Pediu para parar')).toBeInTheDocument()
  })

  it('quem só lê vê o cadastro, sem botão de cadastrar nem de salvar', async () => {
    ;(useListAccounts as unknown as Mock).mockReturnValue({ data: [conta('viewer')], isPending: false })
    detalheLead.mockReturnValue({ data: { ...ANA, fields: [] }, isPending: false })
    await renderizar('/leads?lead=l1')

    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByLabelText('Nome')).toBeDisabled()
    expect(within(dialogo).queryByRole('button', { name: 'Salvar' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Novo lead' })).not.toBeInTheDocument()
  })
})

describe('Contatos — as mesmas pessoas, vistas como contato', () => {
  it('lista com e-mail e cadastra um contato', async () => {
    const usuario = userEvent.setup()
    listaContatos.mockReturnValue(
      pagina<Contact>([{ ...ANA, email: 'ana@x.com.br', origin: 'whatsapp', waiting_first_contact: false, has_messages: true }]),
    )
    criarContato.mockResolvedValue({ ...ANA, fields: [] })
    await renderizar('/contatos')

    expect(await screen.findByText('ana@x.com.br')).toBeInTheDocument()
    // Quem chegou pelo WhatsApp não carrega rótulo de origem.
    expect(screen.queryByText('WhatsApp')).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Abrir a conversa com Ana Souza' })).toBeInTheDocument()

    await usuario.click(screen.getByRole('button', { name: 'Novo contato' }))
    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Telefone (WhatsApp)'), '11 98888-1234')
    await usuario.type(within(dialogo).getByLabelText('E-mail'), 'carla@loja.com')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cadastrar contato' }))

    await waitFor(() =>
      expect(criarContato).toHaveBeenCalledWith('acc-1', { phone: '11 98888-1234', email: 'carla@loja.com' }),
    )
  })
})
