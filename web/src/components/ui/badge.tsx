import { cva, type VariantProps } from 'class-variance-authority'
import type { HTMLAttributes } from 'react'

import { cn } from '@/lib/utils'

/**
 * Porte do `Ex` do kit do v1 (chunk 871), que era o único componente
 * compartilhado — as outras telas repetiam Tailwind inline (lacuna 27).
 * Aqui os tons saem dos tokens, não de hex cravado.
 */
export const badgeVariants = cva(
  'inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-caption font-semibold leading-none',
  {
    variants: {
      tone: {
        neutral: 'border-transparent bg-muted text-muted-foreground',
        primary: 'border-transparent bg-primary-subtle text-primary',
        success: 'border-transparent bg-success-subtle text-success',
        warning: 'border-transparent bg-warning-subtle text-warning',
        destructive:
          'border-transparent bg-destructive-subtle text-destructive',
        ai: 'border-transparent bg-ai-subtle text-ai',
        outline: 'border-border bg-transparent text-foreground',
      },
    },
    defaultVariants: { tone: 'neutral' },
  },
)

const dotTone: Record<NonNullable<BadgeProps['tone']>, string> = {
  neutral: 'bg-muted-foreground',
  primary: 'bg-primary',
  success: 'bg-success',
  warning: 'bg-warning',
  destructive: 'bg-destructive',
  ai: 'bg-ai',
  outline: 'bg-foreground',
}

export interface BadgeProps
  extends HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {
  /** Bolinha de status à esquerda, como nos chips do v1. */
  dot?: boolean
}

export function Badge({
  className,
  tone = 'neutral',
  dot = false,
  children,
  ...props
}: BadgeProps) {
  return (
    <span className={cn(badgeVariants({ tone }), className)} {...props}>
      {dot ? (
        <span
          aria-hidden
          className={cn(
            'h-1.5 w-1.5 shrink-0 rounded-full',
            dotTone[tone ?? 'neutral'],
          )}
        />
      ) : null}
      {children}
    </span>
  )
}
