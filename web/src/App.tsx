import { QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider } from '@tanstack/react-router'
import { I18nextProvider } from 'react-i18next'

import { ToastProvider } from '@/components/ui/toast'
import { TooltipProvider } from '@/components/ui/tooltip'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'
import { ThemeProvider } from '@/lib/theme'
import { router } from '@/routes'

/**
 * Ordem dos providers importa:
 *   i18n  → tudo abaixo pode traduzir, inclusive telas de erro;
 *   Theme → aplica a classe `dark` antes da primeira pintura do router;
 *   Query → o router recebe o `queryClient` no contexto (ver src/routes/index.ts);
 *   Toast → precisa estar acima do router para os toasts de mutação.
 */
export function App() {
  return (
    <I18nextProvider i18n={i18n}>
      <ThemeProvider>
        <QueryClientProvider client={queryClient}>
          <ToastProvider>
            <TooltipProvider delayDuration={400}>
              <RouterProvider router={router} />
            </TooltipProvider>
          </ToastProvider>
        </QueryClientProvider>
      </ThemeProvider>
    </I18nextProvider>
  )
}
