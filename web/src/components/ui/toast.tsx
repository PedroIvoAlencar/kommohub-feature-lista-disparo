import * as ToastPrimitive from '@radix-ui/react-toast'
import { cva, type VariantProps } from 'class-variance-authority'
import { X } from 'lucide-react'
import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from 'react'

import { cn } from '@/lib/utils'

const toastVariants = cva(
  'pointer-events-auto flex w-full items-start gap-3 rounded-lg border p-3.5 shadow-lg data-[state=open]:animate-slide-in-right',
  {
    variants: {
      tone: {
        neutral: 'border-border bg-popover text-popover-foreground',
        success: 'border-success/30 bg-success-subtle text-success',
        warning: 'border-warning/30 bg-warning-subtle text-warning',
        destructive:
          'border-destructive/30 bg-destructive-subtle text-destructive',
      },
    },
    defaultVariants: { tone: 'neutral' },
  },
)

export type ToastTone = NonNullable<VariantProps<typeof toastVariants>['tone']>

export interface ToastOptions {
  title: string
  description?: string
  tone?: ToastTone
  durationMs?: number
}

interface ToastRecord extends ToastOptions {
  id: number
}

interface ToastContextValue {
  toast: (options: ToastOptions) => void
  dismiss: (id: number) => void
}

const ToastContext = createContext<ToastContextValue | null>(null)

let nextId = 0

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastRecord[]>([])

  const dismiss = useCallback((id: number) => {
    setItems((current) => current.filter((item) => item.id !== id))
  }, [])

  const toast = useCallback((options: ToastOptions) => {
    nextId += 1
    setItems((current) => [...current, { ...options, id: nextId }])
  }, [])

  const value = useMemo(() => ({ toast, dismiss }), [toast, dismiss])

  return (
    <ToastContext.Provider value={value}>
      <ToastPrimitive.Provider swipeDirection="right" duration={5000}>
        {children}
        {items.map((item) => (
          <ToastPrimitive.Root
            key={item.id}
            duration={item.durationMs ?? 5000}
            onOpenChange={(open) => {
              if (!open) dismiss(item.id)
            }}
            className={cn(toastVariants({ tone: item.tone ?? 'neutral' }))}
          >
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <ToastPrimitive.Title className="text-callout font-semibold">
                {item.title}
              </ToastPrimitive.Title>
              {item.description ? (
                <ToastPrimitive.Description className="text-callout opacity-90">
                  {item.description}
                </ToastPrimitive.Description>
              ) : null}
            </div>
            <ToastPrimitive.Close className="shrink-0 opacity-60 transition-opacity hover:opacity-100">
              <X className="h-4 w-4" />
              <span className="sr-only">Fechar</span>
            </ToastPrimitive.Close>
          </ToastPrimitive.Root>
        ))}
        <ToastPrimitive.Viewport
          className={cn(
            'pointer-events-none fixed z-[100] flex max-h-screen w-full flex-col gap-2 p-4',
            // Mobile: colado embaixo; desktop: canto inferior direito.
            'bottom-0 right-0 sm:max-w-sm',
          )}
        />
      </ToastPrimitive.Provider>
    </ToastContext.Provider>
  )
}

export function useToast(): ToastContextValue {
  const context = useContext(ToastContext)
  if (!context) {
    throw new Error('useToast precisa estar dentro de <ToastProvider>')
  }
  return context
}
