import { MutationCache, QueryCache, QueryClient } from '@tanstack/react-query'

import { ApiError } from '@/api/http'
import { authStore } from '@/lib/auth'

/**
 * Um QueryClient para o app inteiro. O cliente do orval já devolve os hooks;
 * aqui ficam só as políticas globais.
 */
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // Inbox e listas recebem invalidação por SSE (src/lib/sse.ts). O
      // `staleTime` alto evita o refetch redundante que o v1 fazia a cada
      // troca de aba (lacunas 18 e 19).
      staleTime: 30_000,
      gcTime: 5 * 60_000,
      refetchOnWindowFocus: false,
      retry: (failureCount, error) => {
        // 4xx não se resolve tentando de novo.
        if (error instanceof ApiError && error.status < 500) return false
        return failureCount < 2
      },
    },
    mutations: {
      retry: false,
    },
  },
  queryCache: new QueryCache({
    onError: (error) => {
      if (error instanceof ApiError && error.status === 401) {
        authStore.clear()
        // Sessão morta de vez (o retry com refresh já falhou): ficar na tela
        // com "algo deu errado" lê-se como erro de acesso. Vai para o login
        // preservando onde a pessoa estava.
        if (!window.location.pathname.startsWith('/login')) {
          const volta = encodeURIComponent(
            window.location.pathname + window.location.search,
          )
          window.location.assign(`/login?redirect=${volta}`)
        }
      }
    },
  }),
  mutationCache: new MutationCache({
    onError: (error) => {
      if (error instanceof ApiError && error.status === 401) {
        authStore.clear()
        // Sessão morta de vez (o retry com refresh já falhou): ficar na tela
        // com "algo deu errado" lê-se como erro de acesso. Vai para o login
        // preservando onde a pessoa estava.
        if (!window.location.pathname.startsWith('/login')) {
          const volta = encodeURIComponent(
            window.location.pathname + window.location.search,
          )
          window.location.assign(`/login?redirect=${volta}`)
        }
      }
    },
  }),
})

/**
 * Chaves de query estáveis. Enquanto o cliente do orval não existe, é isto que
 * as telas usam; depois ele passa a gerar as suas e estas ficam só para o que
 * é escrito à mão (SSE, agregados de dashboard).
 */
export const queryKeys = {
  me: () => ['me'] as const,
  accounts: () => ['accounts'] as const,
  account: (accountId: string) => ['accounts', accountId] as const,
  pipelines: (accountId: string) =>
    ['accounts', accountId, 'pipelines'] as const,
  customFields: (accountId: string, entity: string) =>
    ['accounts', accountId, 'custom-fields', entity] as const,
  conversations: (accountId: string, filters?: Record<string, unknown>) =>
    ['accounts', accountId, 'conversations', filters ?? {}] as const,
  conversation: (accountId: string, conversationId: string) =>
    ['accounts', accountId, 'conversations', conversationId] as const,
  automations: (accountId: string) =>
    ['accounts', accountId, 'automations'] as const,
  cadences: (accountId: string) => ['accounts', accountId, 'cadences'] as const,
  agent: (accountId: string) => ['accounts', accountId, 'agent'] as const,
  summaries: (accountId: string) =>
    ['accounts', accountId, 'summaries'] as const,
  notifications: (accountId: string) =>
    ['accounts', accountId, 'notifications'] as const,
  settings: (accountId: string) => ['accounts', accountId, 'settings'] as const,
  dashboard: (accountId: string) =>
    ['accounts', accountId, 'dashboard'] as const,
} as const
