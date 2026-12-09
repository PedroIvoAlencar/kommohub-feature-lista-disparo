import * as TooltipPrimitive from '@radix-ui/react-tooltip'
import {
  forwardRef,
  type ComponentPropsWithoutRef,
  type ElementRef,
  type ReactNode,
} from 'react'

import { cn } from '@/lib/utils'

/**
 * Dica de ferramenta para botões só de ícone: o `aria-label` atende o leitor
 * de tela, mas quem enxerga também merece saber o que o ícone faz sem clicar.
 */
export const TooltipProvider = TooltipPrimitive.Provider
export const Tooltip = TooltipPrimitive.Root
export const TooltipTrigger = TooltipPrimitive.Trigger

export const TooltipContent = forwardRef<
  ElementRef<typeof TooltipPrimitive.Content>,
  ComponentPropsWithoutRef<typeof TooltipPrimitive.Content>
>(({ className, sideOffset = 6, ...props }, ref) => (
  <TooltipPrimitive.Portal>
    <TooltipPrimitive.Content
      ref={ref}
      sideOffset={sideOffset}
      className={cn(
        'z-50 rounded-md bg-primary px-2 py-1 text-caption text-primary-foreground shadow-md',
        'data-[state=delayed-open]:animate-fade-in',
        className,
      )}
      {...props}
    />
  </TooltipPrimitive.Portal>
))
TooltipContent.displayName = TooltipPrimitive.Content.displayName

/**
 * Atalho para o caso comum: um gatilho e um texto. Carrega o próprio
 * Provider para funcionar em qualquer árvore (inclusive nos testes, que
 * montam rotas sem o App por cima).
 */
export function Dica({
  texto,
  children,
}: {
  texto: string
  children: ReactNode
}) {
  return (
    <TooltipPrimitive.Provider delayDuration={400}>
      <Tooltip>
        <TooltipTrigger asChild>{children}</TooltipTrigger>
        <TooltipContent>{texto}</TooltipContent>
      </Tooltip>
    </TooltipPrimitive.Provider>
  )
}
