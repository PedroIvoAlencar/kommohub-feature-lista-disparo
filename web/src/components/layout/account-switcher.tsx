import { useNavigate } from '@tanstack/react-router'
import { Check, ChevronsUpDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { usePodeConectarConta } from '@/lib/permissoes'
import { cn, initials } from '@/lib/utils'

export interface AccountSummary {
  id: string
  name: string
  subdomain: string | null
  /** `ok` desenha a bolinha verde; qualquer outro valor, vermelha. */
  kommoStatus: 'ok' | 'none' | 'invalid' | 'unreachable'
  /** Conta solo não usa Kommo: "não conectado" não é problema dela. */
  solo: boolean
  color: string | null
}

export interface AccountSwitcherProps {
  accounts: readonly AccountSummary[]
  currentAccountId: string | null
  onSelect: (accountId: string) => void
  /** Fecha a sidebar em mobile depois de navegar. */
  onNavigate?: () => void
  /** Sidebar recolhida: só o avatar aparece. */
  compacto?: boolean
}

/**
 * Troca de conta pelo menu do Radix: setas, Esc, busca por digitação e trava
 * de foco vêm de graça — o listbox feito à mão não tinha nenhum.
 */
export function AccountSwitcher({
  accounts,
  currentAccountId,
  onSelect,
  onNavigate,
  compacto = false,
}: AccountSwitcherProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const podeConectar = usePodeConectarConta()

  const current =
    accounts.find((account) => account.id === currentAccountId) ?? accounts[0]

  return (
    <div className={cn('px-3', compacto && 'px-2')}>
      <DropdownMenu>
        <DropdownMenuTrigger
          aria-label={t('nav.switchAccount')}
          className={cn(
            'flex w-full items-center gap-2.5 rounded-lg border border-sidebar-border bg-sidebar-accent text-left transition-colors hover:border-input',
            compacto ? 'justify-center p-1.5' : 'px-2.5 py-2',
          )}
        >
          <span className="relative flex-none">
            <Avatar
              label={current ? initials(current.name) : '—'}
              color={current?.color ?? null}
            />
            {current && !current.solo ? (
              <span
                aria-hidden
                className={cn(
                  'absolute -bottom-0.5 -right-0.5 h-2.5 w-2.5 rounded-full border-2 border-sidebar-accent',
                  current.kommoStatus === 'ok' ? 'bg-success' : 'bg-destructive',
                )}
              />
            ) : null}
          </span>
          {compacto ? null : (
            <>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-callout font-semibold text-sidebar-foreground">
                  {current?.name ?? t('common.none')}
                </span>
                {current?.subdomain ? (
                  <span className="block truncate text-caption text-sidebar-muted">
                    {current.subdomain}.kommo.com
                  </span>
                ) : null}
              </span>
              <ChevronsUpDown className="h-4 w-4 flex-none text-sidebar-muted" />
            </>
          )}
        </DropdownMenuTrigger>

        <DropdownMenuContent
          align="start"
          className="max-h-80 w-[calc(250px-1.5rem)]"
        >
          {accounts.map((account) => (
            <DropdownMenuItem
              key={account.id}
              onSelect={() => onSelect(account.id)}
            >
              <Avatar label={initials(account.name)} color={account.color} />
              <span className="min-w-0 flex-1 truncate">{account.name}</span>
              {account.id === currentAccountId ? (
                <Check className="h-3.5 w-3.5 flex-none" />
              ) : null}
            </DropdownMenuItem>
          ))}

          <DropdownMenuSeparator />

          <DropdownMenuItem
            onSelect={() => {
              void navigate({ to: '/contas' })
              onNavigate?.()
            }}
          >
            {t('nav.seeAllAccounts')}
          </DropdownMenuItem>
          {podeConectar ? (
            <DropdownMenuItem
              className="font-semibold"
              onSelect={() => {
                void navigate({ to: '/contas/conectar' })
                onNavigate?.()
              }}
            >
              {t('nav.connectAccount')}
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

function Avatar({ label, color }: { label: string; color: string | null }) {
  return (
    <span
      className="flex h-7 w-7 flex-none items-center justify-center rounded-lg text-caption font-bold text-white"
      style={{ backgroundColor: color ?? 'hsl(var(--brand))' }}
    >
      {label}
    </span>
  )
}
