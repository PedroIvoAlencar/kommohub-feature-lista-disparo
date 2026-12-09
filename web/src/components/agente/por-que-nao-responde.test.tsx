import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it, vi, type Mock } from 'vitest'

import { useGetSettings } from '@/api/gen/endpoints/settings/settings'
import type { AccountSettings, Agent } from '@/api/gen/model'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'

import { PorQueNaoResponde } from './por-que-nao-responde'

vi.mock('@/api/gen/endpoints/settings/settings', () => ({
  useGetSettings: vi.fn(),
}))
const settingsMock = useGetSettings as unknown as Mock

const AGENTE: Agent = {
  account_id: 'conta-1',
  active: true,
  model: 'gpt-4o-mini',
  model_provider: 'openai',
  temperature: 0.7,
  debounce_seconds: 10,
  max_tool_calls: 4,
  business_days: [1, 2, 3, 4, 5],
  opt_out_words: [],
  system_prompt: 'Atenda bem.',
  // Início igual ao fim é "24 horas": o aviso de horário não entra no teste.
  business_start: '00:00',
  business_end: '00:00',
}

function montar(agente: Agent, settings: Partial<AccountSettings>) {
  settingsMock.mockReturnValue({
    data: { data: settings, status: 200, headers: new Headers() },
  })
  // O aviso tem um Link: precisa de um roteador em volta. A marca "montado"
  // diz quando o roteador já desenhou, para afirmar a AUSÊNCIA de um aviso.
  const raiz = createRootRoute({
    component: () => (
      <>
        <span>montado</span>
        <PorQueNaoResponde accountId="conta-1" agent={agente} />
      </>
    ),
  })
  const router = createRouter({
    routeTree: raiz.addChildren([
      createRoute({ getParentRoute: () => raiz, path: '/agente' }),
      createRoute({ getParentRoute: () => raiz, path: '/configuracoes' }),
    ]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <RouterProvider router={router} />
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

describe('por que o agente não responde, por provedor', () => {
  // A chave que importa é a do provedor do modelo: numa conta na DeepSeek,
  // faltar a chave da OpenAI não cala o agente.
  it('conta na DeepSeek sem chave da DeepSeek: avisa da DeepSeek', async () => {
    montar(
      { ...AGENTE, model: 'deepseek-flash', model_provider: 'deepseek' },
      { openai_configured: true, deepseek_configured: false },
    )
    expect(await screen.findByText(/falta a chave dela/)).toBeTruthy()
    expect(screen.queryByText(/Falta a chave da OpenAI/)).toBeNull()
    // A chave mora em Configurações › IA — o link não pode mandar para a aba
    // do Agente onde ela ficava.
    expect(
      screen.getByRole('link', { name: 'Configurar agora' }).getAttribute('href'),
    ).toBe('/configuracoes?secao=ia')
  })

  it('conta na DeepSeek sem chave da OpenAI: o agente responde, só o áudio fica sem texto', async () => {
    montar(
      { ...AGENTE, model: 'deepseek-flash', model_provider: 'deepseek' },
      { openai_configured: false, deepseek_configured: true },
    )
    expect(await screen.findByText(/áudios dos leads vão chegar sem texto/)).toBeTruthy()
    expect(screen.queryByText('O agente não vai responder')).toBeNull()
  })

  it('conta no Hermes sem chave da OpenAI: nenhum aviso de áudio, o Whisper é da ZielHub', async () => {
    montar(
      { ...AGENTE, model: 'hermes/qwen3.6-35b', model_provider: 'hermes' },
      { openai_configured: false, deepseek_configured: false },
    )
    await screen.findByText('montado')
    expect(screen.queryByText(/áudios dos leads vão chegar sem texto/)).toBeNull()
    expect(screen.queryByText(/Falta a chave da OpenAI/)).toBeNull()
  })

  it('conta na OpenAI com chave da DeepSeek e sem a da OpenAI: avisa da OpenAI', async () => {
    montar(AGENTE, { openai_configured: false, deepseek_configured: true })
    expect(await screen.findByText(/Falta a chave da OpenAI/)).toBeTruthy()
    expect(
      screen.getByRole('link', { name: 'Configurar agora' }).getAttribute('href'),
    ).toBe('/configuracoes?secao=ia')
  })
})
