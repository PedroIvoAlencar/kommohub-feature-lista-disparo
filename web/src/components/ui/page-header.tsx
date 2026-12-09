import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

/**
 * Cabeçalho e moldura únicos de página. Antes cada rota escrevia o próprio
 * `h1` e o próprio padding — e três telas ficaram sem padding nenhum.
 */
export function PageShell({
  children,
  className,
}: {
  children: ReactNode
  className?: string
}) {
  return (
    <div className={cn('flex flex-col gap-5 p-4 md:p-6', className)}>
      {children}
    </div>
  )
}

export function PageHeader({
  title,
  subtitle,
  actions,
  className,
}: {
  title: string
  subtitle?: string
  /** Botões da ação principal, alinhados à direita. */
  actions?: ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        'flex flex-wrap items-start justify-between gap-x-4 gap-y-3',
        className,
      )}
    >
      <div className="flex min-w-0 flex-col gap-0.5">
        <h1 className="text-title">{title}</h1>
        {subtitle ? (
          <p className="text-callout text-muted-foreground">{subtitle}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex flex-none items-center gap-2">{actions}</div>
      ) : null}
    </div>
  )
}
