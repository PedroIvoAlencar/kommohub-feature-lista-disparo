import { type ClassValue, clsx } from 'clsx'
import { extendTailwindMerge } from 'tailwind-merge'

/**
 * O tailwind-merge só conhece a escala padrão. Sem aprender a do painel
 * (tailwind.config.ts › fontSize), ele lê `text-callout` como cor e o descarta
 * ao lado de `text-muted-foreground` — o texto volta aos 16px herdados.
 */
const twMerge = extendTailwindMerge({
  extend: {
    classGroups: {
      'font-size': [
        {
          text: ['caption', 'callout', 'body', 'headline', 'title', 'display'],
        },
      ],
    },
  },
})

/** Junta classes resolvendo conflitos do Tailwind (`px-2 px-4` → `px-4`). */
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs))
}

/**
 * Iniciais de um nome, para os avatares.
 * Portado do helper do v1 (`yC` no chunk 871), que estava duplicado em três
 * chunks diferentes (lacuna 29).
 *
 * O nome do lead chega como a pessoa escreveu no WhatsApp: letras estilizadas
 * (𝑪𝒓𝒊𝒔𝒕𝒊𝒂𝒏𝒆), emoji com tom de pele, sinais compostos. O corte antigo era
 * por unidade UTF-16 e partia esses caracteres ao meio — o avatar mostrava
 * "��". Agora:
 * - NFKC devolve a letra estilizada à letra comum (𝑪 → C), que vira maiúscula;
 * - o corte é por grafema, o caractere que a pessoa enxerga;
 * - enfeite antes da palavra não é inicial ("✨Eliza" conta como Eliza), e
 *   palavra que é só emoji fica de fora — a não ser que o nome seja só isso.
 */
export function initials(name: string): string {
  const palavras = name.normalize('NFKC').trim().split(/\s+/).filter(Boolean)
  const comLetra = palavras
    .map((p) => p.replace(/^[^\p{L}\p{N}]+/u, ''))
    .filter(Boolean)
  const usadas = comLetra.length > 0 ? comLetra : palavras
  if (usadas.length >= 2) {
    return `${primeiros(usadas[0] ?? '', 1)}${primeiros(usadas[1] ?? '', 1)}`.toUpperCase()
  }
  return primeiros(usadas[0] ?? '', 2).toUpperCase() || '?'
}

// Navegador sem Intl.Segmenter (Firefox antes da 125) cai no corte por ponto
// de código: ainda não parte letra estilizada, só emoji composto.
const grafemas =
  typeof Intl.Segmenter === 'function'
    ? new Intl.Segmenter('pt', { granularity: 'grapheme' })
    : null

function primeiros(texto: string, n: number): string {
  if (!grafemas) return Array.from(texto).slice(0, n).join('')
  let out = ''
  let i = 0
  for (const { segment } of grafemas.segment(texto)) {
    if (i++ >= n) break
    out += segment
  }
  return out
}
