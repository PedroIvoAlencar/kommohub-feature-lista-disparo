import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import {
  setDeepseekKey,
  testDeepseekKey,
  useGetSettings,
} from '@/api/gen/endpoints/settings/settings'
import type { AccountSettings } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'

import { SecaoDeepseek } from './deepseek'

vi.mock('@/api/gen/endpoints/settings/settings', () => ({
  useGetSettings: vi.fn(),
  setDeepseekKey: vi.fn(),
  testDeepseekKey: vi.fn(),
  getGetSettingsQueryKey: (id: string) => [`/accounts/${id}/settings`],
}))
vi.mock('@/api/gen/endpoints/agent/agent', () => ({
  getListAgentModelsQueryKey: (id: string) => [`/accounts/${id}/agent/models`],
}))

const settingsMock = useGetSettings as unknown as Mock
const gravarMock = setDeepseekKey as unknown as Mock
const testarMock = testDeepseekKey as unknown as Mock

function montar(settings: Partial<AccountSettings>) {
  settingsMock.mockReturnValue({
    data: { data: settings, status: 200, headers: new Headers() },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <SecaoDeepseek accountId="conta-1" />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

describe('a chave da DeepSeek no agente', () => {
  beforeEach(() => {
    gravarMock.mockReset().mockResolvedValue({ data: { configured: true }, status: 200 })
    testarMock.mockReset()
  })

  // Lacuna 15: remover a chave é destrutivo — o clique abre o diálogo, e só a
  // confirmação dispara a mutação.
  it('mostra só o final da chave e remove só depois de confirmar', async () => {
    montar({ deepseek_configured: true, deepseek_source: 'account', deepseek_hint: 'abcd' })
    expect(screen.getByText('Chave da conta ····abcd')).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: 'Remover chave da conta' }))
    expect(gravarMock).not.toHaveBeenCalled()

    await userEvent.click(await screen.findByRole('button', { name: 'Remover' }))
    expect(gravarMock).toHaveBeenCalledWith('conta-1', { key: '' })
  })

  it('cancelar o diálogo de remoção não dispara nada', async () => {
    montar({ deepseek_configured: true, deepseek_source: 'account', deepseek_hint: 'abcd' })

    await userEvent.click(screen.getByRole('button', { name: 'Remover chave da conta' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Cancelar' }))
    expect(gravarMock).not.toHaveBeenCalled()
  })

  it('grava a chave digitada, sem espaços', async () => {
    montar({ deepseek_configured: false })
    expect(screen.getByText('Sem chave')).toBeTruthy()
    // Chave da plataforma não existe aqui: não há o que remover.
    expect(screen.queryByRole('button', { name: 'Remover chave da conta' })).toBeNull()

    await userEvent.type(screen.getByLabelText('Chave da API da DeepSeek'), '  sk-nova  ')
    await userEvent.click(screen.getByRole('button', { name: 'Salvar' }))
    expect(gravarMock).toHaveBeenCalledWith('conta-1', { key: 'sk-nova' })
  })

  it('o teste diz o que a DeepSeek respondeu', async () => {
    testarMock.mockResolvedValue({
      data: { ok: false, error: 'A DeepSeek recusou esta chave.' },
      status: 200,
    })
    montar({ deepseek_configured: true, deepseek_source: 'global' })
    expect(screen.getByText('Chave da plataforma')).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: 'Testar' }))
    expect(await screen.findByText('A DeepSeek recusou esta chave.')).toBeTruthy()
    expect(testarMock).toHaveBeenCalledWith('conta-1', undefined)
  })
})
