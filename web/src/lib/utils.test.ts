import { describe, expect, it } from 'vitest'

import { cn, initials } from '@/lib/utils'

/**
 * O `cn` resolve conflitos com o tailwind-merge, que só conhece a escala
 * padrão do Tailwind. Sem ensinar a ele a escala tipográfica do painel, ele
 * lê `text-callout` como COR e o descarta ao ver `text-muted-foreground`
 * depois — e o texto volta para 16px herdados. Foi o que aconteceu em
 * produção: prévia da conversa, rótulos da barra lateral e selos gigantes.
 */
describe('cn com a escala tipográfica do painel', () => {
  it.each(['caption', 'callout', 'body', 'headline', 'title', 'display'])(
    'mantém text-%s ao lado de uma cor de texto',
    (tamanho) => {
      const classes = cn(`text-${tamanho}`, 'text-muted-foreground')
      expect(classes).toContain(`text-${tamanho}`)
      expect(classes).toContain('text-muted-foreground')
    },
  )

  it('ainda resolve conflito entre dois tamanhos da escala', () => {
    expect(cn('text-caption', 'text-callout')).toBe('text-callout')
  })

  it('ainda resolve conflito entre duas cores', () => {
    expect(cn('text-ai', 'text-equipe')).toBe('text-equipe')
  })
})

/**
 * Os nomes vêm do WhatsApp do jeito que o lead escreveu. O corte antigo, por
 * unidade UTF-16, partia letra estilizada e emoji ao meio, e a lista de
 * conversas mostrava "��" no avatar. Os casos abaixo são nomes reais desse tipo.
 */
describe('initials', () => {
  it.each([
    ['nome comum', 'Ana Souza', 'AS'],
    ['uma palavra só', 'ana', 'AN'],
    ['letras estilizadas', '𝑪𝒓𝒊𝒔𝒕𝒊𝒂𝒏𝒆 𝒐𝒍𝒊𝒗𝒆𝒊𝒓𝒂', 'CO'],
    ['estilizada numa palavra só', '𝔸𝕝𝕖𝕩𝕒𝕟𝕕𝕣𝕖', 'AL'],
    ['acento', 'élida', 'ÉL'],
    ['emoji depois do nome', 'Léa 🙏🏼👩🏻‍💻🐶', 'LÉ'],
    ['emoji colado no fim', 'Eliza✨', 'EL'],
    ['emoji colado no começo', '✨Eliza Souza', 'ES'],
    ['só emoji', '❤️', '❤️'],
    ['emoji composto inteiro', '👩🏻‍💻', '👩🏻‍💻'],
    ['telefone no lugar do nome', '558388604857', '55'],
    ['vazio', '   ', '?'],
  ])('%s: %s → %s', (_caso, nome, esperado) => {
    expect(initials(nome)).toBe(esperado)
  })

  it('nunca devolve metade de um caractere', () => {
    for (const nome of ['𝑪𝒓𝒊𝒔𝒕𝒊𝒂𝒏𝒆 𝒐𝒍𝒊𝒗𝒆𝒊𝒓𝒂', 'Léa 🙏🏼👩🏻‍💻🐶', '🐶', '𝔸 𝔹']) {
      expect(initials(nome)).not.toMatch(/\p{Cs}/u)
    }
  })
})
