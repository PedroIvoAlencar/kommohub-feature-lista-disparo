import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import {
  listMessages,
  sendAttachments,
  useGetConversation,
  useListConversations,
  useListConversationThreads,
} from '@/api/gen/endpoints/conversations/conversations'
import type { Account, Conversation, Message } from '@/api/gen/model'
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
  // O inbox lê as permissões só para saber quem está logado e oferecer "meus
  // leads". Sem elas o seletor de responsável perde esse atalho e mantém o
  // resto — que é o bastante para um teste de rota.
  useGetMyPermissions: vi.fn(() => ({ data: undefined, isLoading: false })),
}))

vi.mock('@/api/gen/endpoints/conversations/conversations', () => ({
  sendMessage: vi.fn(),
  sendAttachments: vi.fn(),
  useListConversations: vi.fn(),
  useGetConversation: vi.fn(),
  listMessages: vi.fn(),
  getListMessagesQueryKey: (accountId: string, conversationId: string) => [
    `/accounts/${accountId}/conversations/${conversationId}/messages`,
  ],
  // A ficha do lead traz o seletor de responsável; sem ninguém elegível ele só
  // explica o porquê, que é o suficiente para este teste de rota.
  useListAssignees: vi.fn(() => ({ data: undefined, isLoading: false })),
  setConversationAssignee: vi.fn(),
  getListConversationsQueryKey: (accountId: string) => [`/accounts/${accountId}/conversations`],
  // Os fios só existem na conversa de integração (Mercado Livre).
  useListConversationThreads: vi.fn(() => ({ data: undefined })),
  getListConversationThreadsQueryKey: (accountId: string, conversationId: string) => [
    `/accounts/${accountId}/conversations/${conversationId}/threads`,
  ],
  // O caminho no funil, na ficha: vazio basta para a rota.
  useListConversationStageHistory: vi.fn(() => ({ data: { items: [] }, isPending: false, isError: false })),
}))

const contasMock = useListAccounts as unknown as Mock
const listaMock = useListConversations as unknown as Mock
const detalheMock = useGetConversation as unknown as Mock
const mensagensMock = listMessages as unknown as Mock

const CONTA: Account = {
  id: 'conta-1',
  name: 'Clínica Vetor',
  mode: 'kommo',
  role: 'admin',
  kommo_status: 'ok',
  created_at: '2026-01-10T12:00:00Z',
}

const CONVERSA: Conversation = {
  id: '11111111-2222-3333-4444-555555555555',
  name: 'Marina Alves',
  phone: '+5511988887777',
  status: 'handoff',
  paused: false,
  unread: 2,
  stage_label: 'Negociação',
  pipeline_label: 'Comercial',
  last_message_at: new Date(Date.now() - 3 * 60_000).toISOString(),
  last_message_preview: 'Consigo esse horário na quinta?',
  last_message_author: 'lead',
  kommo_url: 'https://exemplo.kommo.com/leads/detail/9',
  external_lead_id: '9',
  created_at: '2026-07-30T12:00:00Z',
}

const MENSAGEM: Message = {
  id: 'msg-1',
  conversation_id: CONVERSA.id,
  author: 'lead',
  type: 'text',
  body: 'Consigo esse horário na quinta?',
  created_at: new Date().toISOString(),
}

function respostaOk<T>(data: T) {
  return {
    data: { data, status: 200, headers: new Headers() },
    isPending: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
  }
}

function paginaDeConversas(itens: Conversation[]) {
  return respostaOk({
    items: itens,
    total: itens.length,
    page: 1,
    per_page: 25,
    has_next: false,
    unread_total: 2,
  })
}

async function renderConversas(url: string) {
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [url] }),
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
  listaMock.mockReturnValue(paginaDeConversas([CONVERSA]))
  detalheMock.mockReturnValue(respostaOk(undefined))
  mensagensMock.mockResolvedValue({
    data: {
      items: [MENSAGEM],
      total: 1,
      page: 1,
      per_page: 50,
      has_next: false,
    },
    status: 200,
    headers: new Headers(),
  })
})

afterEach(() => {
  authStore.clear()
  queryClient.clear()
  vi.clearAllMocks()
})

/** Último objeto de parâmetros que a tela mandou para o hook gerado. */
function ultimosParams(): Record<string, unknown> {
  // O layout também consulta conversas (o contador de "aguardando equipe" da
  // barra lateral, per_page 1). A consulta do inbox é a que pagina de verdade.
  const chamada = listaMock.mock.calls
    .filter((c) => (c[1] as Record<string, unknown>)?.['per_page'] !== 1)
    .at(-1)
  return (chamada?.[1] ?? {}) as Record<string, unknown>
}

describe('/conversas — filtro na URL vira query do servidor (lacunas 17 e 28)', () => {
  it('a consulta inicial já leva paginação e período para o servidor', async () => {
    await renderConversas('/conversas')

    expect(await screen.findByText('Marina Alves')).toBeInTheDocument()
    expect(listaMock.mock.calls.at(-1)?.[0]).toBe('conta-1')
    expect(ultimosParams()).toMatchObject({
      page: 1,
      per_page: 25,
      sort: 'last_message_desc',
    })
    // Período padrão de 7 dias: o recorte é do servidor, não do cliente.
    expect(ultimosParams()['from']).toEqual(expect.any(String))
    expect(ultimosParams()['to']).toEqual(expect.any(String))
  })

  it('o inbox esconde os importados que não escreveram; o filtro mostra só eles', async () => {
    await renderConversas('/conversas')
    expect(await screen.findByText('Marina Alves')).toBeInTheDocument()
    expect(ultimosParams()['imported_waiting']).toBe(false)

    queryClient.clear()
    listaMock.mockClear()
    await renderConversas('/conversas?importados=true')
    await waitFor(() => expect(ultimosParams()['imported_waiting']).toBe(true))
  })

  it('escolher "Aguardando" escreve o filtro na URL e refaz a consulta', async () => {
    const usuario = userEvent.setup()
    const router = await renderConversas('/conversas')

    await usuario.click(
      await screen.findByRole('radio', { name: 'Aguardando' }),
    )

    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({
        status: 'handoff',
        page: 1,
      })
    })

    await waitFor(() => {
      // `handoff` da URL vira `status: ['handoff']` na query — nada de
      // `.filter()` no cliente sobre a lista inteira.
      expect(ultimosParams()).toMatchObject({ status: ['handoff'], page: 1 })
    })
  })

  it('a carteira do deep link vira assignee_user_id na query do servidor', async () => {
    await renderConversas('/conversas?responsavel=user-karol')

    await waitFor(() => {
      // O filtro de carteira segue o mesmo caminho dos outros: da URL direto
      // para a query, sem filtrar no cliente a lista já baixada.
      expect(ultimosParams()).toMatchObject({ assignee_user_id: 'user-karol' })
    })
  })

  it('a sentinela de "sem responsável" vira unassigned, e nunca um id inventado', async () => {
    await renderConversas('/conversas?responsavel=__sem_dono__')

    await waitFor(() => {
      const params = ultimosParams()
      expect(params).toMatchObject({ unassigned: true })
      expect(params).not.toHaveProperty('assignee_user_id')
    })
  })

  it('"Só não lidas" não tem status equivalente: vira unread_only no servidor', async () => {
    const usuario = userEvent.setup()
    await renderConversas('/conversas')

    await usuario.click(await screen.findByRole('button', { name: 'Filtros' }))
    await usuario.click(
      await screen.findByRole('button', { name: /Só não lidas/ }),
    )

    await waitFor(() => {
      expect(ultimosParams()).toMatchObject({ unread_only: true })
    })
    expect(ultimosParams()['status']).toBeUndefined()
  })

  it('selecionar uma conversa preserva os filtros já aplicados', async () => {
    const usuario = userEvent.setup()
    const router = await renderConversas('/conversas?status=handoff')

    await usuario.click(await screen.findByText('Marina Alves'))

    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({
        status: 'handoff',
        conversa: CONVERSA.id,
      })
    })
  })
})

describe('/conversas — deep link (lacuna 28)', () => {
  it('/conversas?status=handoff&conversa=<uuid> abre a thread daquela conversa', async () => {
    await renderConversas(`/conversas?status=handoff&conversa=${CONVERSA.id}`)

    // Cabeçalho da thread e ficha do lead, ambos alimentados pela conversa.
    const thread = await screen.findByRole('region', {
      name: 'Conversa',
    })
    expect(within(thread).getByText('Marina Alves')).toBeInTheDocument()
    expect(within(thread).getByText('+5511988887777')).toBeInTheDocument()

    const ficha = screen.getByRole('complementary', { name: 'Ficha do lead' })
    expect(within(ficha).getByText('Negociação')).toBeInTheDocument()
    expect(within(ficha).getByText('Comercial')).toBeInTheDocument()
    expect(
      within(ficha).getByRole('link', { name: 'Abrir no Kommo' }),
    ).toHaveAttribute('href', CONVERSA.kommo_url)

    // O filtro veio junto no mesmo link.
    expect(ultimosParams()).toMatchObject({ status: ['handoff'] })
  })

  it('mostra estado próprio quando a API responde 501 em vez de tela branca', async () => {
    listaMock.mockReturnValue({
      data: undefined,
      isPending: false,
      isError: true,
      error: new (await import('@/api/http')).ApiError(501, {
        error: 'não implementado',
      }),
      refetch: vi.fn(),
    })

    await renderConversas('/conversas')

    expect(
      await screen.findByText('Inbox ainda não disponível'),
    ).toBeInTheDocument()
  })
})

describe('/conversas — o lead do Instagram', () => {
  const horas = (h: number) => new Date(Date.now() + h * 3_600_000).toISOString()
  const DO_INSTAGRAM: Conversation = {
    ...CONVERSA,
    id: '99999999-2222-3333-4444-555555555555',
    name: 'Maria Souza',
    phone: '',
    channel: 'instagram',
    instagram_username: 'maria.souza',
    last_message_preview: undefined,
    ad: { id: '120212', title: 'Colchão em oferta' },
    reply_window: { automated_until: horas(20), human_until: horas(164) },
  }

  async function abrir(conversa: Conversation) {
    listaMock.mockReturnValue(paginaDeConversas([conversa]))
    detalheMock.mockReturnValue(respostaOk(conversa))
    await renderConversas(`/conversas?conversa=${conversa.id}`)
    return screen.findByRole('region', { name: 'Conversa' })
  }

  it('na lista e na conversa, o lead é o @ com o selo do Instagram; a ficha traz o perfil e o anúncio', async () => {
    const thread = await abrir(DO_INSTAGRAM)

    expect(within(thread).getByText('@maria.souza')).toBeInTheDocument()
    expect(within(thread).getByText('Instagram')).toBeInTheDocument()
    const lista = screen.getByRole('button', { name: /Maria Souza/ })
    expect(within(lista).getByText('Instagram')).toBeInTheDocument()
    expect(within(lista).getByText('@maria.souza')).toBeInTheDocument()

    const ficha = screen.getByRole('complementary', { name: 'Ficha do lead' })
    expect(within(ficha).getByRole('link', { name: '@maria.souza' })).toHaveAttribute('href', 'https://instagram.com/maria.souza')
    expect(within(ficha).getByText('Colchão em oferta')).toBeInTheDocument()
    expect(within(ficha).queryByText('Telefone')).not.toBeInTheDocument()
  })

  it('dentro das 24 horas a IA e a equipe respondem, sem o gravador de áudio', async () => {
    const thread = await abrir(DO_INSTAGRAM)

    expect(within(thread).getByText(/A IA e a equipe podem responder até/)).toBeInTheDocument()
    expect(within(thread).getByRole('textbox')).toBeEnabled()
    expect(within(thread).queryByRole('button', { name: 'Gravar áudio' })).not.toBeInTheDocument()
  })

  it('entre 24 horas e 7 dias só a equipe responde; depois, a caixa fecha e diz por quê', async () => {
    const thread = await abrir({ ...DO_INSTAGRAM, reply_window: { automated_until: horas(-4), human_until: horas(140) } })
    expect(within(thread).getByText(/só a equipe responde/)).toBeInTheDocument()
    expect(within(thread).getByRole('textbox')).toBeEnabled()
  })

  it('com a janela fechada, a caixa de envio fica desligada', async () => {
    const thread = await abrir({ ...DO_INSTAGRAM, reply_window: { automated_until: horas(-170), human_until: horas(-2) } })

    expect(within(thread).getByText(/Janela fechada/)).toBeInTheDocument()
    const caixa = within(thread).getByRole('textbox')
    expect(caixa).toBeDisabled()
    expect(caixa).toHaveAttribute('placeholder', 'O lead precisa escrever de novo para a conversa reabrir.')
    expect(within(thread).getByRole('button', { name: 'Enviar' })).toBeDisabled()
  })

  it('anonimizar o lead do Instagram confirma digitando o @', async () => {
    const usuario = userEvent.setup()
    await abrir(DO_INSTAGRAM)
    const ficha = screen.getByRole('complementary', { name: 'Ficha do lead' })
    await usuario.click(within(ficha).getByRole('button', { name: 'Anonimizar dados do titular' }))

    const dialogo = await screen.findByRole('dialog')
    const confirma = within(dialogo).getByRole('button', { name: 'Anonimizar definitivamente' })
    await usuario.type(within(dialogo).getByLabelText('Motivo (vai para o registro de auditoria)'), 'pedido do titular')
    await usuario.type(within(dialogo).getByLabelText('Digite o Instagram do lead (@maria.souza) para confirmar'), 'maria.souza')
    expect(confirma).toBeDisabled()
    await usuario.type(within(dialogo).getByLabelText('Digite o Instagram do lead (@maria.souza) para confirmar'), '{Home}@')
    expect(confirma).toBeEnabled()
  })
})

describe('/conversas — a pergunta do Mercado Livre', () => {
  const DO_ML: Conversation = {
    ...CONVERSA,
    id: '77777777-2222-3333-4444-555555555555',
    name: 'JOAO.COMPRAS',
    phone: '',
    channel: 'mercadolivre',
    integration_username: 'JOAO.COMPRAS',
    origin: 'mercadolivre',
    last_message_preview: undefined,
  }

  it('o lead é o apelido com o selo; a caixa responde a pergunta, pública e sem anexo nem áudio', async () => {
    ;(useListConversationThreads as unknown as Mock).mockReturnValue({
      data: {
        status: 200,
        data: {
          items: [{
            type: 'pergunta', id: '111', status: 'open', public: true, single_reply: true, max_chars: 2000,
            accepts_media: false, created_at: '2026-10-16T13:41:00Z', context: { title: 'Chácara Serra Azul' },
          }],
          next: { type: 'pergunta', id: '111' },
        },
      },
    })
    listaMock.mockReturnValue(paginaDeConversas([DO_ML]))
    detalheMock.mockReturnValue(respostaOk(DO_ML))
    await renderConversas(`/conversas?conversa=${DO_ML.id}`)
    const thread = await screen.findByRole('region', { name: 'Conversa' })

    // O apelido é o nome: aparece uma vez, com o selo do canal.
    expect(within(thread).getAllByText('JOAO.COMPRAS')).toHaveLength(1)
    expect(within(thread).getByText('Mercado Livre')).toBeInTheDocument()
    expect(within(thread).getByText('Respondendo à pergunta sobre Chácara Serra Azul')).toBeInTheDocument()
    expect(within(thread).getByRole('note')).toHaveTextContent('Resposta pública')
    expect(within(thread).queryByRole('button', { name: 'Gravar áudio' })).not.toBeInTheDocument()
    expect(within(thread).queryByTestId('entrada-de-anexos')).not.toBeInTheDocument()

    const ficha = screen.getByRole('complementary', { name: 'Ficha do lead' })
    expect(within(ficha).getByText('Apelido no Mercado Livre')).toBeInTheDocument()
    expect(within(ficha).queryByText('Telefone')).not.toBeInTheDocument()
  })
})

describe('/conversas — anexos pela caixa de resposta', () => {
  const anexosMock = sendAttachments as unknown as Mock
  const pdf = () => new File(['%PDF'], 'proposta.pdf', { type: 'application/pdf' })
  const png = () => new File(['png'], 'foto.png', { type: 'image/png' })
  const xlsx = () => new File(['PK'], 'planilha.xlsx', { type: 'application/vnd.ms-excel' })

  async function abrir(conversa: Conversation = CONVERSA) {
    listaMock.mockReturnValue(paginaDeConversas([conversa]))
    detalheMock.mockReturnValue(respostaOk(conversa))
    await renderConversas(`/conversas?conversa=${conversa.id}`)
    const thread = await screen.findByRole('region', { name: 'Conversa' })
    return { thread, entrada: within(thread).getByTestId('entrada-de-anexos') as HTMLInputElement }
  }

  it('os arquivos saem com o texto como legenda e a chave do rascunho; a caixa limpa', async () => {
    const usuario = userEvent.setup()
    anexosMock.mockResolvedValue({ messages: [{ id: 'm1' }, { id: 'm2' }], failed: [] })
    const { thread, entrada } = await abrir()

    await usuario.upload(entrada, [png(), pdf()])
    expect(within(thread).getByText('foto.png')).toBeInTheDocument()
    expect(within(thread).getByText('proposta.pdf')).toBeInTheDocument()
    // Com arquivo no rascunho, o microfone sai: são dois envios diferentes.
    expect(within(thread).queryByRole('button', { name: 'Gravar áudio' })).not.toBeInTheDocument()

    await usuario.type(within(thread).getByRole('textbox'), 'Segue o material')
    await usuario.click(within(thread).getByRole('button', { name: 'Enviar' }))

    await waitFor(() => expect(anexosMock).toHaveBeenCalledTimes(1))
    const [conta, conversa, corpo, params] = anexosMock.mock.calls[0] as [string, string, { files: File[]; caption?: string }, { idempotency_key: string }]
    expect([conta, conversa]).toEqual([CONTA.id, CONVERSA.id])
    expect(corpo.files.map((f) => f.name)).toEqual(['foto.png', 'proposta.pdf'])
    expect(corpo.caption).toBe('Segue o material')
    expect(params.idempotency_key).toMatch(/^[A-Za-z0-9-]{8,64}$/)
    await waitFor(() => expect(within(thread).queryByText('proposta.pdf')).not.toBeInTheDocument())
    expect(within(thread).getByRole('textbox')).toHaveValue('')
  })

  it('o quarto arquivo fica de fora com o aviso, e remover libera o lugar', async () => {
    const usuario = userEvent.setup()
    const { thread, entrada } = await abrir()

    await usuario.upload(entrada, [pdf(), png(), new File(['x'], 'c.pdf', { type: 'application/pdf' }), new File(['y'], 'quarto.pdf', { type: 'application/pdf' })])
    expect(within(thread).getByRole('alert')).toHaveTextContent('"quarto.pdf" ficou de fora')
    expect(within(thread).queryByText('quarto.pdf')).not.toBeInTheDocument()

    await usuario.click(within(thread).getByRole('button', { name: 'Remover foto.png' }))
    expect(within(thread).queryByText('foto.png')).not.toBeInTheDocument()
    expect(within(thread).getByText('proposta.pdf')).toBeInTheDocument()
  })

  it('no Instagram, o seletor oferece só imagem, vídeo e PDF, e a planilha é recusada na hora', async () => {
    const usuario = userEvent.setup({ applyAccept: false })
    const doInstagram: Conversation = {
      ...CONVERSA,
      phone: '',
      channel: 'instagram',
      instagram_username: 'maria.souza',
      reply_window: {
        automated_until: new Date(Date.now() + 3_600_000).toISOString(),
        human_until: new Date(Date.now() + 100 * 3_600_000).toISOString(),
      },
    }
    const { thread, entrada } = await abrir(doInstagram)

    expect(entrada).toHaveAttribute('accept', 'image/jpeg,image/png,video/mp4,video/quicktime,video/webm,application/pdf')
    await usuario.upload(entrada, [xlsx(), pdf()])
    expect(within(thread).getByRole('alert')).toHaveTextContent('No Instagram só vão imagens JPG ou PNG, vídeos e PDF — "planilha.xlsx" não vai.')
    expect(within(thread).getByText('proposta.pdf')).toBeInTheDocument()
    expect(within(thread).queryByText('planilha.xlsx')).not.toBeInTheDocument()
  })

  it('arrastar arquivos para a caixa anexa; colar um print também', async () => {
    const { thread } = await abrir()
    const rodape = within(thread).getByRole('textbox').closest('footer')!

    fireEvent.dragOver(rodape, { dataTransfer: { types: ['Files'], files: [] } })
    expect(within(thread).getByText('Solte para anexar (até 3 arquivos)')).toBeInTheDocument()
    fireEvent.drop(rodape, { dataTransfer: { types: ['Files'], files: [pdf()] } })
    expect(within(thread).getByText('proposta.pdf')).toBeInTheDocument()

    fireEvent.paste(within(thread).getByRole('textbox'), { clipboardData: { files: [png()] } })
    expect(within(thread).getByText('foto.png')).toBeInTheDocument()
  })

  it('quando o provedor recusa um no meio, fica só o que não saiu, e o aviso diz qual', async () => {
    const usuario = userEvent.setup()
    anexosMock.mockResolvedValue({
      messages: [{ id: 'm1' }],
      failed: [{ index: 1, file_name: 'proposta.pdf', error: 'O provedor não aceitou este arquivo.' }],
    })
    const { thread, entrada } = await abrir()

    await usuario.upload(entrada, [png(), pdf()])
    await usuario.type(within(thread).getByRole('textbox'), 'Veja')
    await usuario.click(within(thread).getByRole('button', { name: 'Enviar' }))

    expect(await screen.findByText('Nem tudo saiu: proposta.pdf')).toBeInTheDocument()
    expect(within(thread).queryByText('foto.png')).not.toBeInTheDocument()
    expect(within(thread).getByText('proposta.pdf')).toBeInTheDocument()
    expect(within(thread).getByRole('textbox')).toHaveValue('')

    // Tentar de novo é outro rascunho: outra chave.
    anexosMock.mockResolvedValue({ messages: [{ id: 'm2' }], failed: [] })
    await usuario.click(within(thread).getByRole('button', { name: 'Enviar' }))
    await waitFor(() => expect(anexosMock).toHaveBeenCalledTimes(2))
    const chaves = anexosMock.mock.calls.map((c) => (c[3] as { idempotency_key: string }).idempotency_key)
    expect(chaves[0]).not.toBe(chaves[1])
  })
})
