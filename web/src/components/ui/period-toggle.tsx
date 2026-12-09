import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'
import { PERIODS, type Period } from '@/routes/search'

/**
 * Seletor de período compartilhado por dashboard, resumos e notificações. O
 * valor vem da URL (search param), então o componente é controlado — ele não
 * guarda estado próprio, só emite a troca.
 */
export function PeriodToggle({
  value,
  onChange,
}: {
  value: Period
  onChange: (period: Period) => void
}) {
  const { t } = useTranslation()
  const rotulos: Record<Period, string> = {
    hoje: t('period.today'),
    '7d': t('period.days7'),
    '30d': t('period.days30'),
    '90d': t('period.days90'),
  }

  return (
    <div
      className="inline-flex rounded-lg border bg-card p-0.5 text-callout"
      role="group"
      aria-label={t('period.label')}
    >
      {PERIODS.map((p) => (
        <button
          key={p}
          type="button"
          onClick={() => onChange(p)}
          aria-pressed={value === p}
          className={cn(
            'rounded-md px-2.5 py-1 font-medium transition-colors',
            value === p
              ? 'bg-primary text-primary-foreground'
              : 'text-muted-foreground hover:text-foreground',
          )}
        >
          {rotulos[p]}
        </button>
      ))}
    </div>
  )
}

/**
 * Converte o período da URL nos dias que o endpoint de overview espera. O tipo
 * de retorno é o literal 1|7|30|90 de propósito: é exatamente o enum
 * `GetOverviewDays` do contrato, então casa sem cast.
 */
export function periodEmDias(period: Period): 1 | 7 | 30 | 90 {
  switch (period) {
    case 'hoje':
      return 1
    case '7d':
      return 7
    case '30d':
      return 30
    case '90d':
      return 90
  }
}
