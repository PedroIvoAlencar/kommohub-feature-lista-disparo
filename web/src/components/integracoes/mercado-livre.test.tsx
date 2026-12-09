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
import { useListAllStages, useListPipelines } from '@/api/gen/endpoints/pipelines/pipelines'
import type { IntegrationAccount, IntegrationApp } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { queryClient } from '@/lib/queryClient'
import type { AbaDaIntegracao } from '@/routes/search'

import { SecaoMercadoLivre } from './mercado-livre'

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
vi.mock('@/api/gen/endpoints/pipelines/pipelines', () => ({
  useListPipelines: vi.fn(),
  useListAllStages: vi.fn(),
}))
vi.mock('@/lib/permissoes', () => ({ usePodeAjustarEnvios: vi.fn() }))

const lerApp = useGetIntegrationApp as unknown as Mock
const lerContas = useListIntegrationAccounts as unknown as Mock
const gravarApp = setIntegrationApp as unknown as Mock
const conectar = connectIntegration as unknown as Mock
const ajustar = updateIntegrationAccount as unknown as Mock
const desconectar = disconnectIntegrationAccount as unknown as Mock
const sincronizar = syncIntegrationAccount as unknown as Mock
const lerFunis = useListPipelines as unknown as Mock
const lerEtapas = useListAllStages as unknown as Mock
const podeEditar = usePodeAjustarEnvios as unknown as Mock

const APP: IntegrationApp = {
  configured: false,
  redirect_uri: 'https://painel.teste/integracao-mercadolivre/oauth/retorno',
  notifications_url: 'https://painel.teste/integracao-mercadolivre/notificacoes/conta-1',
}

const LOJA: IntegrationAccount = {
  id: 'ml-1',
  external_id: '123456789',
  username: 'LOJA_TESTE',
  name: 'Loja Teste',
  status: 'active',
  ai_enabled: false,
  ai_public_enabled: false,
  source_label: 'Mercado Livre',
  lead_from_orders: false,
  use_as_catalog: false,
  connected_at: '2026-10-15T10:00:00Z',
  pending: 2,
  failures: 0,
}

const trocouDeAba = vi.fn()

/** A página guarda a aba na URL; aqui, um estado faz esse papel. */
function ComAba({ volta }: { volta?: { conectado?: boolean; erro?: string } }) {
  const [aba, setAba] = useState<AbaDaIntegracao | undefined>()
  return (
    <SecaoMercadoLivre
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
  lerFunis.mockReturnValue({ data: { data: [{ id: 'funil-1', name: 'Vendas' }], status: 200 } })
  lerEtapas.mockReturnValue({
    data: {
      data: [
        { id: 'etapa-1', pipeline_id: 'funil-1', name: 'Novo' },
        { id: 'etapa-2', pipeline_id: 'funil-1', name: 'Pago' },
      ],
      status: 200,
    },
  })
  gravarApp.mockResolvedValue({ data: APP, status: 200 })
  ajustar.mockResolvedValue({ data: LOJA, status: 200 })
  desconectar.mockResolvedValue({ status: 204 })
  sincronizar.mockResolvedValue({ status: 202 })
  conectar.mockResolvedValue({ data: { authorize_url: 'https://auth.mercadolivre.com.br/authorization?client_id=123' }, status: 200 })
  Object.defineProperty(window, 'location', { configurable: true, value: { ...window.location, assign: irPara } })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('Mercado Livre nas integrações', () => {
  it('sem app salvo, abre no passo a passo do DevCenter', async () => {
    const usuario = userEvent.setup()
    montar(APP)

    expect(screen.getByRole('tab', { name: 'App do Mercado Livre' })).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByLabelText('URL de redirecionamento')).toHaveValue(APP.redirect_uri)
    expect(screen.getByLabelText('URL de notificações')).toHaveValue(APP.notifications_url)
    expect(screen.getByText(/questions, messages, orders_v2 e items/)).toBeInTheDocument()

    // Na aba das contas, não dá para conectar ainda — e o atalho leva de volta ao app.
    await usuario.click(screen.getByRole('tab', { name: 'Contas' }))
    expect(screen.getByRole('button', { name: 'Conectar Mercado Livre' })).toBeDisabled()
    expect(screen.getByText('Salve o App ID e a Secret Key antes de conectar.')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Configurar o app' }))
    expect(trocouDeAba).toHaveBeenLastCalledWith('app')
    expect(screen.getByLabelText('App ID')).toBeInTheDocument()
  })

  it('o primeiro app salvo leva à aba das contas', async () => {
    const usuario = userEvent.setup()
    montar(APP)

    await usuario.type(screen.getByLabelText('App ID'), '123')
    await usuario.type(screen.getByLabelText('Secret Key'), 'segredo')
    await usuario.click(screen.getByRole('button', { name: 'Salvar app' }))
    await waitFor(() => expect(trocouDeAba).toHaveBeenLastCalledWith('contas'))
    expect(gravarApp).toHaveBeenCalledWith('conta-1', 'mercadolivre', { client_id: '123', client_secret: 'segredo' })
  })

  it('com app salvo, abre nas contas; sem nenhuma, diz como conectar', () => {
    montar({ ...APP, configured: true, client_id: '123' })

    expect(screen.getByRole('tab', { name: 'Contas' })).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByText('Nenhuma conta de vendedor conectada ainda.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Conectar Mercado Livre' })).toBeEnabled()
  })

  it('salva o app mandando a Secret Key só quando foi digitada', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, client_id: '123', client_secret_hint: '····abcd' })
    await usuario.click(screen.getByRole('tab', { name: 'App do Mercado Livre' }))

    expect(screen.getByLabelText('Secret Key')).toHaveAttribute('placeholder', 'Gravada: ····abcd. Preencha só para trocar.')
    expect(screen.getByLabelText('Secret Key')).toHaveValue('')
    const id = screen.getByLabelText('App ID')
    await usuario.clear(id)
    await usuario.type(id, '456')
    await usuario.click(screen.getByRole('button', { name: 'Salvar app' }))
    await waitFor(() => expect(gravarApp).toHaveBeenLastCalledWith('conta-1', 'mercadolivre', { client_id: '456' }))

    await usuario.type(screen.getByLabelText('Secret Key'), 'segredo-novo')
    await usuario.click(screen.getByRole('button', { name: 'Salvar app' }))
    await waitFor(() =>
      expect(gravarApp).toHaveBeenLastCalledWith('conta-1', 'mercadolivre', { client_id: '456', client_secret: 'segredo-novo' }),
    )
    // Trocar um app que já existia não muda de aba.
    expect(trocouDeAba).not.toHaveBeenCalledWith('contas')
  })

  it('conectar leva o navegador à autorização do Mercado Livre', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, client_id: '123' })

    await usuario.click(screen.getByRole('button', { name: 'Conectar Mercado Livre' }))
    await waitFor(() => expect(irPara).toHaveBeenCalledWith('https://auth.mercadolivre.com.br/authorization?client_id=123'))
    expect(conectar).toHaveBeenCalledWith('conta-1', 'mercadolivre')
  })

  it('com uma conta já conectada, o botão conecta outra', () => {
    montar({ ...APP, configured: true, client_id: '123' }, [LOJA])
    expect(screen.getByRole('button', { name: 'Conectar outra conta' })).toBeEnabled()
  })

  it('a volta do Mercado Livre diz o que aconteceu', () => {
    const { unmount } = montar(APP, [], { conectado: true })
    expect(screen.getByRole('status')).toHaveTextContent('Mercado Livre conectado.')
    unmount()

    const segunda = montar(APP, [], { erro: 'estado_invalido' })
    expect(screen.getByRole('alert')).toHaveTextContent('O link de conexão venceu ou já foi usado.')
    segunda.unmount()

    montar(APP, [], { erro: 'algo-que-nao-conhecemos' })
    expect(screen.getByRole('alert')).toHaveTextContent('O Mercado Livre não aceitou a conexão.')
  })

  it('os interruptores nascem desligados e cada um manda só o que mudou', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, client_id: '123' }, [LOJA])

    expect(screen.getByText('2 avisos esperando processamento')).toBeInTheDocument()
    expect(screen.getByText('A resposta a uma pergunta é pública e não pode ser editada nem apagada no Mercado Livre.')).toBeInTheDocument()

    const perguntas = screen.getByRole('switch', { name: 'A IA responde as perguntas dos anúncios' })
    expect(perguntas).not.toBeChecked()
    await usuario.click(perguntas)
    await waitFor(() => expect(ajustar).toHaveBeenLastCalledWith('conta-1', 'mercadolivre', 'ml-1', { ai_public_enabled: true }))

    await usuario.click(screen.getByRole('switch', { name: 'A IA responde as mensagens pós-venda' }))
    await waitFor(() => expect(ajustar).toHaveBeenLastCalledWith('conta-1', 'mercadolivre', 'ml-1', { ai_enabled: true }))

    await usuario.click(screen.getByRole('switch', { name: 'Usar os anúncios como catálogo da IA' }))
    await waitFor(() => expect(ajustar).toHaveBeenLastCalledWith('conta-1', 'mercadolivre', 'ml-1', { use_as_catalog: true }))

    await usuario.click(screen.getByRole('switch', { name: 'Cada venda cria um lead no funil' }))
    await waitFor(() => expect(ajustar).toHaveBeenLastCalledWith('conta-1', 'mercadolivre', 'ml-1', { lead_from_orders: true }))
    // Desligado, nem pergunta pelos funis.
    expect(lerFunis).toHaveBeenLastCalledWith('conta-1', expect.objectContaining({ query: expect.objectContaining({ enabled: false }) }))
  })

  it('catálogo ligado mostra a leitura dos anúncios e lembra da ferramenta', () => {
    const { unmount } = montar({ ...APP, configured: true, client_id: '123' }, [{ ...LOJA, use_as_catalog: true }])
    expect(screen.getByText('Lendo os anúncios no Mercado Livre. Eles aparecem aqui em alguns minutos.')).toBeInTheDocument()
    expect(screen.getByText(/Ligue-a em Agente IA › Ferramentas/)).toBeInTheDocument()
    unmount()

    const lido = new Date(Date.now() - 5 * 60 * 1000).toISOString()
    montar({ ...APP, configured: true, client_id: '123' }, [
      { ...LOJA, use_as_catalog: true, catalog_items: 42, catalog_synced_at: lido, catalog_error: 'O Mercado Livre pediu para esperar.' },
    ])
    expect(screen.getByText(/^42 anúncios ativos no catálogo · lidos /)).toBeInTheDocument()
    expect(screen.getByText('O Mercado Livre pediu para esperar.')).toBeInTheDocument()
  })

  it('catálogo desligado não mostra o estado dos anúncios', () => {
    montar({ ...APP, configured: true, client_id: '123' }, [{ ...LOJA, catalog_items: 42 }])
    expect(screen.queryByText(/anúncios ativos no catálogo/)).not.toBeInTheDocument()
    expect(screen.queryByText(/Agente IA › Ferramentas/)).not.toBeInTheDocument()
  })

  it('a etapa do lead da venda aparece como "Funil › Etapa"', () => {
    montar({ ...APP, configured: true, client_id: '123' }, [{ ...LOJA, lead_from_orders: true, lead_stage_id: 'etapa-2' }])

    expect(screen.getByLabelText('Etapa do lead da venda')).toHaveTextContent('Vendas › Pago')
  })

  it('conta expirada explica como voltar e não mostra os ajustes', () => {
    montar({ ...APP, configured: true, client_id: '123' }, [{ ...LOJA, status: 'expired' }])

    expect(screen.getByText('Expirada')).toBeInTheDocument()
    expect(screen.getByText(/não aceitou mais o acesso a esta conta/)).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Buscar o que ficou para trás' })).not.toBeInTheDocument()
  })

  it('sincronizar e desconectar; desconectar pede confirmação', async () => {
    const usuario = userEvent.setup()
    montar({ ...APP, configured: true, client_id: '123' }, [LOJA])

    await usuario.click(screen.getByRole('button', { name: 'Buscar o que ficou para trás' }))
    await waitFor(() => expect(sincronizar).toHaveBeenCalledWith('conta-1', 'mercadolivre', 'ml-1'))

    await usuario.click(screen.getByRole('button', { name: 'Desconectar' }))
    expect(desconectar).not.toHaveBeenCalled()
    const dialogo = await screen.findByRole('dialog')
    expect(within(dialogo).getByText('Desconectar a conta LOJA_TESTE do Mercado Livre?')).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Desconectar' }))
    await waitFor(() => expect(desconectar).toHaveBeenCalledWith('conta-1', 'mercadolivre', 'ml-1'))
  })

  it('quem só lê vê a configuração, sem conectar nem mexer', async () => {
    const usuario = userEvent.setup()
    podeEditar.mockReturnValue(false)
    montar({ ...APP, configured: true, client_id: '123' }, [LOJA])

    expect(screen.queryByRole('button', { name: /Conectar/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Desconectar' })).not.toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'A IA responde as mensagens pós-venda' })).toBeDisabled()

    await usuario.click(screen.getByRole('tab', { name: 'App do Mercado Livre' }))
    expect(screen.queryByRole('button', { name: 'Salvar app' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('App ID')).toBeDisabled()
  })
})
