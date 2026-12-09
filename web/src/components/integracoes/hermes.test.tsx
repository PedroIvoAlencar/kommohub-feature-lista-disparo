import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import { regenerateHermesKey, setHermesKey, testHermes, useGetHermesSettings } from '@/api/gen/endpoints/integrations/integrations'
import type { HermesSettings } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { queryClient } from '@/lib/queryClient'

import { SecaoHermes } from './hermes'

vi.mock('@/api/gen/endpoints/integrations/integrations', () => ({
  useGetHermesSettings: vi.fn(),
  setHermesKey: vi.fn(),
  regenerateHermesKey: vi.fn(),
  testHermes: vi.fn(),
  getGetHermesSettingsQueryKey: (a: string) => [`/accounts/${a}/integrations/hermes/settings`],
  getListIntegrationsQueryKey: (a: string) => [`/accounts/${a}/integrations`],
}))
vi.mock('@/lib/permissoes', () => ({ usePodeAjustarEnvios: vi.fn() }))

const lerEstado = useGetHermesSettings as unknown as Mock
const gravar = setHermesKey as unknown as Mock
const gerarOutra = regenerateHermesKey as unknown as Mock
const testar = testHermes as unknown as Mock
const podeEditar = usePodeAjustarEnvios as unknown as Mock

const PLATAFORMA: HermesSettings = { available: true, enabled: true, key_source: 'platform', automatic: false }

function montar(estado: HermesSettings) {
  lerEstado.mockReturnValue({ data: { data: estado, status: 200 } })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <SecaoHermes accountId="conta-1" onAba={() => {}} />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  podeEditar.mockReturnValue(true)
  gravar.mockResolvedValue({ data: PLATAFORMA, status: 200 })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('Hermes nas integrações', () => {
  it('diz onde escolher o modelo e que chave vale', () => {
    montar(PLATAFORMA)
    expect(screen.getByText(/Agente IA › Comportamento/)).toBeInTheDocument()
    expect(screen.getByText('Chave da ZielHub')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Usar a chave da ZielHub' })).not.toBeInTheDocument()
  })

  it('salva a chave própria e volta para a da ZielHub', async () => {
    const usuario = userEvent.setup()
    const { unmount } = montar(PLATAFORMA)
    await usuario.type(screen.getByLabelText('Chave própria'), 'sk-virtual-123')
    await usuario.click(screen.getByRole('button', { name: 'Salvar chave' }))
    await waitFor(() => expect(gravar).toHaveBeenCalledWith('conta-1', { key: 'sk-virtual-123' }))
    unmount()

    montar({ ...PLATAFORMA, key_source: 'account', key_hint: '····-123' })
    expect(screen.getByText('Gravada: ····-123.')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Usar a chave da ZielHub' }))
    await waitFor(() => expect(gravar).toHaveBeenLastCalledWith('conta-1', { key: '' }))
  })

  it('o teste mostra os modelos e avisa quando o modelo não chama ferramentas', async () => {
    const usuario = userEvent.setup()
    testar.mockResolvedValue({
      data: {
        ok: true,
        models: ['hermes/qwen3.6-35b', 'hermes/qwen-rapido'],
        tool_calling: false,
        detail: 'O modelo qwen3.6-35b responde, mas não chamou a ferramenta pedida.',
      },
      status: 200,
    })
    montar(PLATAFORMA)
    await usuario.click(screen.getByRole('button', { name: 'Testar o Hermes' }))
    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('não chamou a ferramenta pedida')
    expect(status).toHaveTextContent('Modelos disponíveis: qwen3.6-35b, qwen-rapido')
    expect(status.className).toContain('text-warning')
  })

  it('sem chave nenhuma, não dá para testar', () => {
    montar({ ...PLATAFORMA, key_source: 'none' })
    expect(screen.getByText('Sem chave')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Testar o Hermes' })).toBeDisabled()
  })

  it('com a geração automática, não pede chave: mostra a gerada e deixa trocar', async () => {
    const usuario = userEvent.setup()
    gerarOutra.mockResolvedValue({ data: PLATAFORMA, status: 200 })
    montar({ available: true, enabled: true, key_source: 'account', key_hint: '····a1b2', automatic: true })

    expect(screen.getByText('Chave desta conta, gerada automaticamente')).toBeInTheDocument()
    expect(screen.getByText('Gravada: ····a1b2.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Chave própria')).not.toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Gerar nova chave' }))
    await waitFor(() => expect(gerarOutra).toHaveBeenCalledWith('conta-1'))
  })

  it('instalação sem o Hermes diz isso e mais nada', () => {
    montar({ available: false, enabled: false, key_source: 'none', automatic: false })
    expect(screen.getByText('O Hermes não está disponível nesta instalação.')).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })
})
