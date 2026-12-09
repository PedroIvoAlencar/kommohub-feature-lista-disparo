import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { describe, expect, it } from 'vitest'

/**
 * A paleta é verificada aqui, não em revisão de código: quem trocar um hex em
 * `index.css` e derrubar um contraste abaixo do WCAG vê o teste quebrar com o
 * par exato. Texto pequeno pede 4,5:1; componente de interface (borda de
 * campo, trilho), 3:1.
 */

const css = readFileSync(resolve(__dirname, '../index.css'), 'utf8')

type Tema = Record<string, [number, number, number]>

function extrairTema(bloco: string): Tema {
  const tema: Tema = {}
  // `--nome: H S% L%` — os canais HSL crus que o Tailwind consome.
  for (const m of bloco.matchAll(
    /--([\w-]+):\s*([\d.]+)\s+([\d.]+)%\s+([\d.]+)%/g,
  )) {
    const [, nome, h, s, l] = m
    if (nome) tema[nome] = [Number(h), Number(s), Number(l)]
  }
  return tema
}

const inicioClaro = css.indexOf(':root {')
const inicioEscuro = css.indexOf('.dark {')
const claro = extrairTema(css.slice(inicioClaro, inicioEscuro))
const escuro = { ...claro, ...extrairTema(css.slice(inicioEscuro)) }

function luminancia([h, s, l]: [number, number, number]): number {
  const a = (s / 100) * Math.min(l / 100, 1 - l / 100)
  const canal = (n: number) => {
    const k = (n + h / 30) % 12
    const c = l / 100 - a * Math.max(-1, Math.min(k - 3, Math.min(9 - k, 1)))
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * canal(0) + 0.7152 * canal(8) + 0.0722 * canal(4)
}

function contraste(tema: Tema, a: string, b: string): number {
  const ca = tema[a]
  const cb = tema[b]
  if (!ca) throw new Error(`token --${a} não existe no CSS`)
  if (!cb) throw new Error(`token --${b} não existe no CSS`)
  const claro = Math.max(luminancia(ca), luminancia(cb))
  const sombrio = Math.min(luminancia(ca), luminancia(cb))
  return (claro + 0.05) / (sombrio + 0.05)
}

/** [texto, fundo, mínimo] — o mínimo 3 é para componentes, não texto. */
const pares: Array<[string, string, number]> = [
  ['foreground', 'background', 4.5],
  ['foreground', 'canvas', 4.5],
  ['foreground', 'muted', 4.5],
  ['muted-foreground', 'background', 4.5],
  ['muted-foreground', 'canvas', 4.5],
  ['muted-foreground', 'muted', 4.5],
  ['primary-foreground', 'primary', 4.5],
  ['brand-foreground', 'brand', 4.5],
  ['ai', 'background', 4.5],
  ['ai', 'ai-subtle', 4.5],
  ['ai-foreground', 'ai', 4.5],
  ['equipe', 'background', 4.5],
  ['equipe', 'equipe-subtle', 4.5],
  ['equipe-foreground', 'equipe', 4.5],
  ['warning', 'background', 4.5],
  ['warning', 'warning-subtle', 4.5],
  ['warning-foreground', 'warning', 4.5],
  ['success', 'background', 4.5],
  ['success', 'success-subtle', 4.5],
  ['destructive', 'background', 4.5],
  ['destructive', 'destructive-subtle', 4.5],
  ['destructive-foreground', 'destructive', 4.5],
  ['foreground', 'ai-subtle', 4.5],
  ['foreground', 'equipe-subtle', 4.5],
  ['sidebar-foreground', 'sidebar', 4.5],
  ['sidebar-section', 'sidebar', 4.5],
  // Componentes: borda de campo e anel de foco.
  ['input', 'background', 3],
  ['ring', 'background', 3],
]

describe.each([
  ['claro', claro],
  ['escuro', escuro],
] as const)('contraste dos tokens no tema %s', (_nome, tema) => {
  it.each(pares)('%s sobre %s alcança %s:1', (texto, fundo, minimo) => {
    expect(contraste(tema, texto, fundo)).toBeGreaterThanOrEqual(minimo)
  })
})
