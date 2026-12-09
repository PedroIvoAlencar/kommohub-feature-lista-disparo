import * as ToggleGroupPrimitive from '@radix-ui/react-toggle-group'
import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

export interface SegmentedOption<T extends string> {
  value: T
  label: ReactNode
}

/**
 * Controle segmentado único do painel: escolhe UMA opção entre poucas, com
 * setas do teclado e roving focus do Radix. Substitui os três controles que
 * cada tela inventava (alternador do Funis, PeriodToggle, chips de filtro).
 */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
  className,
}: {
  value: T
  onChange: (value: T) => void
  options: readonly SegmentedOption<T>[]
  /** Rótulo acessível do grupo. */
  label: string
  className?: string
}) {
  return (
    <ToggleGroupPrimitive.Root
      type="single"
      value={value}
      onValueChange={(next) => {
        // O Radix emite '' ao clicar na opção já ativa; um segmented sempre
        // tem uma escolha, então o clique repetido não desmarca.
        if (next) onChange(next as T)
      }}
      aria-label={label}
      className={cn(
        'inline-flex max-w-full overflow-x-auto rounded-lg border border-border bg-card p-0.5 text-callout',
        className,
      )}
    >
      {options.map((option) => (
        <ToggleGroupPrimitive.Item
          key={option.value}
          value={option.value}
          className={cn(
            'flex items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 py-1 font-medium transition-colors',
            'data-[state=on]:bg-primary data-[state=on]:text-primary-foreground',
            'data-[state=off]:text-muted-foreground data-[state=off]:hover:text-foreground',
          )}
        >
          {option.label}
        </ToggleGroupPrimitive.Item>
      ))}
    </ToggleGroupPrimitive.Root>
  )
}
