import { DEFAULT_LOCALE } from '@/i18n'

/**
 * Formatação de dinheiro do painel.
 *
 * O contrato manda valor sempre em **centavos** (`*_cents`, inteiro) justamente
 * para não trafegar ponto flutuante. A conversão para reais e a máscara
 * (`R$ 1.234,56`) moram aqui, num só lugar: escrever `R$` à mão no JSX é o tipo
 * de string em português fora do catálogo que a lacuna 13 pune, e a vírgula
 * decimal errada é o clássico bug de moeda.
 */
const formatadorBRL = new Intl.NumberFormat(DEFAULT_LOCALE, {
  style: 'currency',
  currency: 'BRL',
})

/**
 * `12345` (centavos) → `R$ 123,45`. Devolve `null` quando não há valor — quem
 * chama decide se isso vira um traço (lacuna 05: coluna vazia é uma ausência de
 * verdade, não um `R$ 0,00` inventado).
 */
export function formatarBRL(centavos: number | null | undefined): string | null {
  if (centavos === null || centavos === undefined) return null
  return formatadorBRL.format(centavos / 100)
}
