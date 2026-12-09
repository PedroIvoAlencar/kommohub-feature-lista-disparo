import { authStore, refreshSession } from '@/lib/auth'

/**
 * Mutator do orval: todo hook gerado passa por aqui.
 *
 * Responsabilidades:
 *   • prefixo `/api` (proxy do Vite em dev, mesmo domínio em produção);
 *   • `credentials: 'include'` para o cookie httpOnly de refresh viajar;
 *   • Authorization com o access token em memória;
 *   • um retry único no 401, depois de renovar a sessão.
 */

export const API_BASE = '/api'

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly body: unknown,
  ) {
    super(`HTTP ${status}`)
    this.name = 'ApiError'
  }
}

function buildUrl(url: string): string {
  if (url.startsWith('http://') || url.startsWith('https://')) return url
  return `${API_BASE}${url.startsWith('/') ? url : `/${url}`}`
}

function withAuth(init: RequestInit): RequestInit {
  const headers = new Headers(init.headers)
  headers.set('Accept', 'application/json')
  const token = authStore.getAccessToken()
  if (token) headers.set('Authorization', `Bearer ${token}`)
  return { ...init, headers, credentials: 'include' }
}

async function parse<T>(response: Response): Promise<T> {
  if (response.status === 204) return undefined as T
  const text = await response.text()
  if (!text) return undefined as T
  return JSON.parse(text) as T
}

export async function apiFetch<T>(
  url: string,
  init: RequestInit = {},
): Promise<T> {
  const target = buildUrl(url)

  let response = await fetch(target, withAuth(init))

  // 401 → renova uma vez e repete. Se falhar de novo, a sessão acabou mesmo.
  if (response.status === 401 && !target.includes('/auth/')) {
    const renewed = await refreshSession()
    if (renewed) {
      response = await fetch(target, withAuth(init))
    }
  }

  if (!response.ok) {
    throw new ApiError(response.status, await parse<unknown>(response))
  }

  return parse<T>(response)
}

/**
 * Baixa um arquivo pela API (relatório CSV, exportação): mesma autenticação e
 * renovação de sessão do apiFetch, mas o corpo volta como Blob — o parse de
 * JSON do apiFetch quebraria num CSV.
 */
export async function apiBaixar(url: string): Promise<Blob> {
  const target = buildUrl(url)
  const comAceite = (init: RequestInit): RequestInit => {
    const final = withAuth(init)
    const headers = new Headers(final.headers)
    headers.set('Accept', '*/*')
    return { ...final, headers }
  }
  let response = await fetch(target, comAceite({}))
  if (response.status === 401) {
    const renewed = await refreshSession()
    if (renewed) response = await fetch(target, comAceite({}))
  }
  if (!response.ok) {
    throw new ApiError(response.status, await parse<unknown>(response).catch(() => null))
  }
  return response.blob()
}

export default apiFetch
