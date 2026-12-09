import type { LucideIcon } from 'lucide-react'
import { forwardRef, type ButtonHTMLAttributes, type ReactNode } from 'react'

import { Dica } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

/**
 * Ação de linha única do painel: botão de ícone de 32px com dica e rótulo
 * acessível. Antes cada tela tinha a sua — `<button>` nu sem área de clique,
 * ghost, outline ou link de texto, conforme o dia.
 */
export interface AcaoDeLinhaProps
  extends ButtonHTMLAttributes<HTMLButtonElement> {
  icone: LucideIcon
  /** Rótulo da dica e do leitor de tela — diga o objeto: "Editar o funil X". */
  rotulo: string
  destrutiva?: boolean
}

export const AcaoDeLinha = forwardRef<HTMLButtonElement, AcaoDeLinhaProps>(
  ({ icone: Icone, rotulo, destrutiva = false, className, ...props }, ref) => (
    <Dica texto={rotulo}>
      <button
        ref={ref}
        type="button"
        aria-label={rotulo}
        className={cn(
          'flex h-8 w-8 items-center justify-center rounded-md transition-colors',
          destrutiva
            ? 'text-muted-foreground hover:bg-destructive-subtle hover:text-destructive'
            : 'text-muted-foreground hover:bg-accent hover:text-foreground',
          'disabled:pointer-events-none disabled:opacity-50',
          className,
        )}
        {...props}
      >
        <Icone className="h-4 w-4" />
      </button>
    </Dica>
  ),
)
AcaoDeLinha.displayName = 'AcaoDeLinha'

/** Agrupa as ações no fim da linha, com o espaçamento certo. */
export function AcoesDeLinha({ children }: { children: ReactNode }) {
  return <div className="flex items-center justify-end gap-1">{children}</div>
}
