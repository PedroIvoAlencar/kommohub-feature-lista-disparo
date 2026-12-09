import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { authStore } from '@/lib/auth'
import { queryClient } from '@/lib/queryClient'
import { ThemeProvider } from '@/lib/theme'
import { routeTree } from '@/routes'

/**
 * Prova de ponta a ponta da lacuna 28: abrir a URL direto tem de cair na aba
 * certa. Se algum dia alguém trocar um `<Tabs value={search.tab}>` por um
 * `defaultValue`, este teste quebra.
 */
async function renderAt(path: string) {
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [path] }),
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
  // Sessão em memória: o layout `_panel` exige autenticação antes de montar.
  authStore.set({ accessToken: 'test', expiresAt: Date.now() + 60_000 })
})

afterEach(() => {
  authStore.clear()
  queryClient.clear()
})

describe('deep link das abas', () => {
  it('/agente?tab=ferramentas abre direto em Ferramentas', async () => {
    await renderAt('/agente?tab=ferramentas')

    expect(
      await screen.findByRole('tab', { name: 'Ferramentas' }),
    ).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tab', { name: 'Prompt' })).toHaveAttribute(
      'aria-selected',
      'false',
    )
  })

  it('/agente sem params abre em Prompt', async () => {
    await renderAt('/agente')

    expect(await screen.findByRole('tab', { name: 'Prompt' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
  })

  it('/campos?entidade=empresa abre direto em Empresa', async () => {
    await renderAt('/campos?entidade=empresa')

    expect(await screen.findByRole('tab', { name: 'Empresa' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
  })

  it('/automacoes?tab=publico abre no filtro "Quem a IA atende"', async () => {
    await renderAt('/automacoes?tab=publico')

    expect(
      await screen.findByRole('tab', { name: 'Quem a IA atende' }),
    ).toHaveAttribute('aria-selected', 'true')
  })

  it('/configuracoes?secao=ia reúne as três chaves de IA', async () => {
    await renderAt('/configuracoes?secao=ia')

    for (const titulo of ['OpenAI', 'DeepSeek', 'Resposta em áudio']) {
      expect(
        await screen.findByRole('heading', { name: titulo }),
      ).toBeInTheDocument()
    }
  })

  it('o link antigo ?secao=openai cai na seção de IA, não no Kommo', async () => {
    await renderAt('/configuracoes?secao=openai')

    expect(
      await screen.findByRole('heading', { name: 'DeepSeek' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Kommo' })).toBeNull()
  })

  it('aba inexistente na URL degrada para o padrão em vez de quebrar', async () => {
    await renderAt('/agente?tab=chutei-qualquer-coisa')

    expect(await screen.findByRole('tab', { name: 'Prompt' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
  })
})
