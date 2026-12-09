import '@testing-library/jest-dom/vitest'

import { cleanup } from '@testing-library/react'
import { afterEach, vi } from 'vitest'

afterEach(() => {
  cleanup()
})

// jsdom não implementa scrollTo, e o `scrollRestoration` do router o chama.
window.scrollTo = vi.fn() as unknown as typeof window.scrollTo

// jsdom não implementa scrollTo em elemento, e a thread virtualizada o usa
// para abrir a conversa no fim.
if (!Element.prototype.scrollTo) {
  Element.prototype.scrollTo =
    vi.fn() as unknown as typeof Element.prototype.scrollTo
}

// jsdom não implementa ResizeObserver, do qual o `@tanstack/react-virtual`
// depende para medir a área de rolagem da thread.
if (!globalThis.ResizeObserver) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver
}

// O ambiente de teste não expõe localStorage (o do Node é experimental e vem
// desligado), e o store de conta persiste a conta selecionada nele. Um stub em
// memória basta para o persist do zustand não estourar.
if (!globalThis.localStorage) {
  const memoria = new Map<string, string>()
  globalThis.localStorage = {
    getItem: (k: string) => memoria.get(k) ?? null,
    setItem: (k: string, v: string) => void memoria.set(k, String(v)),
    removeItem: (k: string) => void memoria.delete(k),
    clear: () => memoria.clear(),
    key: (i: number) => [...memoria.keys()][i] ?? null,
    get length() {
      return memoria.size
    },
  } as Storage
}

// jsdom não implementa EventSource, e o layout do painel abre um stream SSE
// por conta selecionada (tempo real, lacuna 16). No teste, um stub inerte.
if (!globalThis.EventSource) {
  globalThis.EventSource = class {
    onmessage: ((ev: MessageEvent) => void) | null = null
    onerror: ((ev: Event) => void) | null = null
    onopen: ((ev: Event) => void) | null = null
    readyState = 0
    close() {}
    addEventListener() {}
    removeEventListener() {}
  } as unknown as typeof EventSource
}

// jsdom não implementa matchMedia, e o ThemeProvider depende dele.
if (!window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }),
  })
}
