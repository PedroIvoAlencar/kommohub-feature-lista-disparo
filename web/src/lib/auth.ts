/**
 * ── Guarda de tokens ─────────────────────────────────────────────────────────
 *
 * O v1 guardava `kh_access` e `kh_refresh` em `localStorage`. Isso é o pior
 * cenário para XSS: qualquer script injetado (inclusive de uma dependência
 * comprometida) lê o refresh token e ganha uma sessão de 7 dias que sobrevive
 * ao fechamento do navegador. Como o v1 também embarcava modo demo e
 * credenciais reais no bundle (lacunas 20 e 25), a superfície era grande.
 *
 * ALVO desta v2:
 *   • access token  → SOMENTE em memória (este módulo). Some no refresh da aba,
 *     não é legível por `localStorage`/`sessionStorage`, não vaza em backup de
 *     perfil do navegador.
 *   • refresh token → cookie `httpOnly` + `Secure` + `SameSite=Strict`, emitido
 *     e rotacionado pela API. O JavaScript nunca o vê. `POST /auth/refresh` é
 *     chamado com `credentials: 'include'` e devolve um access novo.
 *
 * TRADE-OFF que a fase 1 (§11 do PLANO-V2) precisa fechar:
 *   – O cookie httpOnly exige que SPA e API sejam same-site. A topologia alvo
 *     (`app.` + `api.` sob o mesmo domínio registrável, ou `/api` atrás do
 *     mesmo CloudFront) atende; se o backend acabar em outro domínio, o
 *     `SameSite=Strict` cai e é preciso CSRF token explícito.
 *   – Access só em memória significa um `POST /auth/refresh` a cada carga de
 *     página (custo: um round-trip no boot). É o preço, e é barato.
 *   – "Manter conectado" (hoje decorativo, lacuna 22) vira TTL maior no cookie
 *     de refresh, decidido no servidor — nunca persistindo token no cliente.
 *
 * Até a API expor o cookie, `bootstrap()` simplesmente falha e o usuário cai no
 * login. NÃO reintroduza `localStorage` aqui sem revisitar este comentário.
 */

export interface Session {
  readonly accessToken: string
  /** epoch ms de expiração do access, para renovar antes de estourar. */
  readonly expiresAt: number
}

type Listener = (session: Session | null) => void

let session: Session | null = null
const listeners = new Set<Listener>()

/** Renova com folga: 60 s antes do vencimento. */
const REFRESH_SKEW_MS = 60_000

function emit(): void {
  for (const listener of listeners) listener(session)
}

export const authStore = {
  get(): Session | null {
    return session
  },

  getAccessToken(): string | null {
    if (!session) return null
    if (Date.now() >= session.expiresAt) return null
    return session.accessToken
  },

  isAuthenticated(): boolean {
    return authStore.getAccessToken() !== null
  },

  /** Precisa renovar em breve (ou já venceu). */
  isStale(): boolean {
    if (!session) return true
    return Date.now() >= session.expiresAt - REFRESH_SKEW_MS
  },

  set(next: Session | null): void {
    session = next
    emit()
  },

  clear(): void {
    session = null
    emit()
  },

  subscribe(listener: Listener): () => void {
    listeners.add(listener)
    return () => {
      listeners.delete(listener)
    }
  },
}

export interface TokenResponse {
  access_token: string
  /** Segundos de vida do access, como no OAuth2. */
  expires_in: number
}

function toSession(payload: TokenResponse): Session {
  return {
    accessToken: payload.access_token,
    expiresAt: Date.now() + payload.expires_in * 1000,
  }
}

/**
 * Troca o cookie de refresh por um access novo.
 *
 * Todas as chamadas concorrentes compartilham a mesma promise: se três queries
 * levarem 401 ao mesmo tempo, sai UM refresh, não três (o v1 disparava um por
 * request e chegava a invalidar a própria rotação).
 */
let inFlight: Promise<Session | null> | null = null

export function refreshSession(): Promise<Session | null> {
  inFlight ??= (async () => {
    try {
      const response = await fetch('/api/auth/refresh', {
        method: 'POST',
        credentials: 'include',
        headers: { Accept: 'application/json' },
      })
      if (!response.ok) {
        authStore.clear()
        return null
      }
      const next = toSession((await response.json()) as TokenResponse)
      authStore.set(next)
      return next
    } catch {
      authStore.clear()
      return null
    } finally {
      inFlight = null
    }
  })()

  return inFlight
}

/** Chamado uma vez no boot do app, antes de decidir login × painel. */
export async function bootstrapSession(): Promise<Session | null> {
  if (authStore.isAuthenticated()) return authStore.get()
  return refreshSession()
}

export async function login(email: string, password: string): Promise<Session> {
  const response = await fetch('/api/auth/login', {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify({ email, password }),
  })
  if (!response.ok) {
    throw new AuthError(response.status)
  }
  const next = toSession((await response.json()) as TokenResponse)
  authStore.set(next)
  return next
}

/**
 * Cria a organização e já entra — o cadastro devolve o mesmo par de tokens do
 * login, então quem acabou de digitar a senha não precisa digitá-la de novo.
 *
 * Fetch direto como o `login` acima, e pelo mesmo motivo: é a resposta que
 * alimenta o authStore, e o cliente gerado não conhece esse efeito.
 */
export async function cadastrar(dados: {
  name: string
  company: string
  email: string
  password: string
}): Promise<Session> {
  const response = await fetch('/api/auth/signup', {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(dados),
  })
  if (!response.ok) {
    throw new AuthError(response.status)
  }
  const next = toSession((await response.json()) as TokenResponse)
  authStore.set(next)
  return next
}

/** Invalida o refresh no servidor (revogação em Redis) e limpa a memória. */
export async function logout(): Promise<void> {
  try {
    await fetch('/api/auth/logout', { method: 'POST', credentials: 'include' })
  } finally {
    authStore.clear()
  }
}

export class AuthError extends Error {
  constructor(readonly status: number) {
    super(`Falha de autenticação (${status})`)
    this.name = 'AuthError'
  }
}
