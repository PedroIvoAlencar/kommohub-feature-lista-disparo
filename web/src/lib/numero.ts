import { DEFAULT_LOCALE } from '@/i18n'

const formatadorPercentual = new Intl.NumberFormat(DEFAULT_LOCALE, {
  style: 'percent',
  maximumFractionDigits: 1,
})

/**
 * `0.625` → `62,5%`. O contrato manda taxa como fração (0 a 1), e a vírgula
 * decimal é do locale, não do JSX.
 */
export function formatarPercentual(fracao: number | null | undefined): string | null {
  if (fracao === null || fracao === undefined) return null
  return formatadorPercentual.format(fracao)
}
