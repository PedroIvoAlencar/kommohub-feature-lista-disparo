import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import {
  connectInstagram,
  disconnectInstagramAccount,
  setInstagramApp,
  updateInstagramAccount,
  useGetInstagramApp,
  useListInstagramAccounts,
} from '@/api/gen/endpoints/instagram/instagram'
import type { InstagramAccount, InstagramApp } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { queryClient } from '@/lib/queryClient'

import { SecaoInstagram } from './instagram'

vi.mock('@/api/gen/endpoints/instagram/instagram', () => ({
  useGetInstagramApp: vi.fn(),
  useListInstagramAccounts: vi.fn(),
  setInstagramApp: vi.fn(),
  connectInstagram: vi.fn(),
  updateInstagramAccount: vi.fn(),
  disconnectInstagramAccount: vi.fn(),
  getGetInstagramAppQueryKey: (a: string) => [`/accounts/${a}/instagram/app`],
  getListInstagramAccountsQueryKey: (a: string) => [`/accounts/${a}/instagram/accounts`],
}))
vi.mock('@/lib/permissoes', () => ({ usePodeAjustarEnvios: vi.fn() }))

const lerApp = useGetInstagramApp as unknown as Mock
const lerContas = useListInstagramAccounts as unknown as Mock
const gravarApp = setInstagramApp as unknown as Mock
const conectar = connectInstagram as unknown as Mock
const ajustar = updateInstagramAccount as unknown as Mock
const desconectar = disconnectInstagramAccount as unknown as Mock
const podeEditar = usePodeAjustarEnvios as unknown as Mock

const APP: InstagramApp = {
  configured: false,
  redirect_uri: 'https://painel.teste/api/oauth/instagram/callback',
  webhook_url: 'https://painel.teste/api/webhooks/instagram/conta-1',
  verify_token: 'token-de-verificacao-0123456789ab',
}

const LOJA: InstagramAccount = {
  id: 'ig-1',
  ig_user_id: '17841400000000001',
  username: 'loja',
  name: 'Loja',
  status: 'active',
  ai_enabled: true,
  source_label: 'Instagram',
  bot_disclosure: 'Aqui é o assistente virtual da {{empresa}}.',
  connected_at: '2026-09-29T10:00:00Z',
}

function montar(app: InstagramApp, contas: InstagramAccount[] = [], voltaDaMeta?: { conectado?: boolean; erro?: string }) {
  lerApp.mockReturnValue({ data: { data: app, status: 200 } })
  lerContas.mockReturnValue({ data: { data: contas, status: 200 } })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <SecaoInstagram accountId="conta-1" voltaDaMeta={voltaDaMeta} />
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
  conectar.mockResolvedValue({ data: { authorize_url: 'https://www.instagram.com/oauth/authorize?client_id=app-1' }, status: 200 })
  Object.defineProperty(window, 'location', { configurable: true, value: { ...window.location, assign: irPara } })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('Instagram Direct nas configurações', () => {
  it('mostra o que colar na Meta, e não deixa conectar antes de o app estar salvo', () => {
    montar(APP)

    expect(screen.getByLabelText('URL de redirecionamento do OAuth')).toHaveValue(APP.redirect_uri)
    expect(screen.getByLabelText('URL de retorno dos webhooks')).toHaveValue(APP.webhook_url)
    expect(screen.getByLabelText('Token de verificação')).toHaveValue(APP.verify_token)
    expect(screen.getByRole('button', { name: 'Conectar Instagram' })).toBeDisabled()
    expect(screen.getByText('Salve o ID e a chave secreta do app antes de conectar.')).toBeInTheDocument()
    expect(screen.getByText(/desligue a integração de Instagram do próprio Kommo/)).toBeInTheDocument()
  })

  it('salva o app mandando o segredo só quando foi digitado', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, app_id: 'app-1', app_secret_hint: '····1234' })

    expect(screen.getByLabelText('Chave secreta do app do Instagram')).toHaveAttribute('placeholder', 'Gravada: ····1234. Preencha só para trocar.')
    const id = screen.getByLabelText('ID do app do Instagram')
    await usuario.clear(id)
    await usuario.type(id, 'app-2')
    await usuario.click(screen.getByRole('button', { name: 'Salvar app' }))
    await waitFor(() => expect(gravarApp).toHaveBeenLastCalledWith('conta-1', { app_id: 'app-2' }))

    await usuario.type(screen.getByLabelText('Chave secreta do app do Instagram'), 'segredo-novo')
    await usuario.click(screen.getByRole('button', { name: 'Salvar app' }))
    await waitFor(() => expect(gravarApp).toHaveBeenLastCalledWith('conta-1', { app_id: 'app-2', app_secret: 'segredo-novo' }))
  })

  it('conectar leva o navegador à autorização da Meta', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, app_id: 'app-1' })

    await usuario.click(screen.getByRole('button', { name: 'Conectar Instagram' }))
    await waitFor(() => expect(irPara).toHaveBeenCalledWith('https://www.instagram.com/oauth/authorize?client_id=app-1'))
    expect(conectar).toHaveBeenCalledWith('conta-1')
  })

  it('a volta da Meta diz o que aconteceu', () => {
    const { unmount } = montar(APP, [], { conectado: true })
    expect(screen.getByRole('status')).toHaveTextContent('Instagram conectado.')
    unmount()

    const segunda = montar(APP, [], { erro: 'webhooks' })
    expect(screen.getByRole('alert')).toHaveTextContent('recusou ligar o recebimento de mensagens')
    segunda.unmount()

    montar(APP, [], { erro: 'algo-que-nao-conhecemos' })
    expect(screen.getByRole('alert')).toHaveTextContent('A Meta não aceitou a conexão.')
  })

  it('ajusta a IA e o aviso da conta, e desconectar pede confirmação', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, app_id: 'app-1' }, [LOJA])

    await usuario.click(screen.getByRole('switch', { name: 'A IA atende nesta conta' }))
    await waitFor(() => expect(ajustar).toHaveBeenLastCalledWith('conta-1', 'ig-1', { ai_enabled: false }))

    const aviso = screen.getByLabelText('Aviso de atendimento automático')
    await usuario.clear(aviso)
    expect(screen.getByRole('button', { name: 'Salvar aviso' })).toBeDisabled()
    await usuario.type(aviso, 'Oi! Sou o robô da loja.')
    await usuario.click(screen.getByRole('button', { name: 'Salvar aviso' }))
    await waitFor(() => expect(ajustar).toHaveBeenLastCalledWith('conta-1', 'ig-1', { bot_disclosure: 'Oi! Sou o robô da loja.' }))

    await usuario.click(screen.getByRole('button', { name: 'Desconectar' }))
    expect(desconectar).not.toHaveBeenCalled()
    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText('Desconectar o Instagram @loja?')).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Desconectar' }))
    await waitFor(() => expect(desconectar).toHaveBeenCalledWith('conta-1', 'ig-1'))
  })

  it('quem só lê vê a configuração, sem conectar nem mexer', () => {
    podeEditar.mockReturnValue(false)
    montar({ ...APP, configured: true, app_id: 'app-1' }, [LOJA])

    expect(screen.queryByRole('button', { name: 'Conectar Instagram' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Salvar app' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Desconectar' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('ID do app do Instagram')).toBeDisabled()
    expect(screen.getByRole('switch', { name: 'A IA atende nesta conta' })).toBeDisabled()
  })
})
