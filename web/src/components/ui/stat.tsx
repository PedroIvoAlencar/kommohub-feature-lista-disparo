import type { ReactNode } from 'react'

import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

/**
 * Cartão de número do dashboard. `hint` explica o número quando ele precisa de
 * contexto (ex.: custo não monitorado nesta fase). `tone` destaca alertas.
 */
export function Stat({
  label,
  value,
  hint,
  tone = 'default',
  loading = false,
}: {
  label: string
  value: ReactNode
  hint?: string
  tone?: 'default' | 'warning' | 'danger'
  loading?: boolean
}) {
  return (
    <Card className="flex flex-col gap-1 p-4">
      <span className="text-caption font-medium text-muted-foreground">
        {label}
      </span>
      {loading ? (
        <Skeleton className="h-7 w-16" />
      ) : (
        <span
          className={cn(
            'text-2xl font-semibold tabular-nums tracking-tight',
            tone === 'warning' && 'text-warning',
            tone === 'danger' && 'text-destructive',
          )}
        >
          {value}
        </span>
      )}
      {hint ? (
        <span className="text-caption text-muted-foreground">{hint}</span>
      ) : null}
    </Card>
  )
}
