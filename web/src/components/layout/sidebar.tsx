import * as DialogPrimitive from '@radix-ui/react-dialog'
import { Link, useRouterState } from '@tanstack/react-router'
import { PanelLeft, PanelLeftClose, X } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  AccountSwitcher,
  type AccountSummary,
} from '@/components/layout/account-switcher'
import {
  ACCOUNT_NAV,
  GENERAL_NAV,
  type NavItem,
} from '@/components/layout/navigation'
import { Dica } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

export interface SidebarProps {
  accounts: readonly AccountSummary[]
  currentAccountId: string | null
  onSelectAccount: (accountId: string) => void
  counts?: Partial<Record<NonNullable<NavItem['badge']>, number>>
  /** Só vale em telas < lg; no desktop a sidebar está sempre presente. */
  open: boolean
  onClose: () => void
}

const COLAPSO_KEY = 'kh_sidebar_colapsada'

function lerColapso(): boolean {
  try {
    return localStorage.getItem(COLAPSO_KEY) === '1'
  } catch {
    return false
  }
}

/**
 * Lacuna 30 do PLANO-V2: "Sem responsividade — sidebar fixa, sem mobile".
 *
 * Dois modos, o mesmo conteúdo:
 *   • ≥ lg  → coluna no fluxo do layout, recolhível a uma régua de ícones
 *             (a preferência fica no navegador de quem recolheu);
 *   • < lg  → gaveta em Radix Dialog, com trava de foco e Esc de graça.
 */
export function Sidebar({
  accounts,
  currentAccountId,
  onSelectAccount,
  counts,
  open,
  onClose,
}: SidebarProps) {
  const { t } = useTranslation()
  const [colapsada, setColapsada] = useState(lerColapso)

  useEffect(() => {
    try {
      localStorage.setItem(COLAPSO_KEY, colapsada ? '1' : '0')
    } catch {
      /* preferência de UI, não é crítico persistir */
    }
  }, [colapsada])

  return (
    <>
      {/* Mobile: gaveta com trava de foco. */}
      <DialogPrimitive.Root
        open={open}
        onOpenChange={(aberta) => {
          if (!aberta) onClose()
        }}
      >
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="fixed inset-0 z-40 bg-scrim data-[state=open]:animate-fade-in lg:hidden" />
          <DialogPrimitive.Content
            aria-describedby={undefined}
            className="fixed inset-y-0 left-0 z-50 flex w-[250px] flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground data-[state=open]:animate-fade-in lg:hidden"
          >
            <DialogPrimitive.Title className="sr-only">
              {t('common.appName')}
            </DialogPrimitive.Title>
            <ConteudoDaSidebar
              accounts={accounts}
              currentAccountId={currentAccountId}
              onSelectAccount={onSelectAccount}
              {...(counts ? { counts } : {})}
              colapsada={false}
              onNavigate={onClose}
              fechamento={
                <DialogPrimitive.Close
                  aria-label={t('common.closeMenu')}
                  className="rounded-md p-1 text-sidebar-muted transition-colors hover:text-sidebar-foreground"
                >
                  <X className="h-4 w-4" />
                </DialogPrimitive.Close>
              }
            />
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>

      {/* Desktop: parte do fluxo, recolhível. */}
      <aside
        aria-label={t('common.appName')}
        className={cn(
          'hidden min-h-0 flex-none flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground lg:flex',
          colapsada ? 'w-[56px]' : 'w-[232px]',
        )}
      >
        <ConteudoDaSidebar
          accounts={accounts}
          currentAccountId={currentAccountId}
          onSelectAccount={onSelectAccount}
          {...(counts ? { counts } : {})}
          colapsada={colapsada}
          onNavigate={() => {}}
          fechamento={
            <Dica
              texto={t(colapsada ? 'common.expandMenu' : 'common.collapseMenu')}
            >
              <button
                type="button"
                onClick={() => setColapsada((v) => !v)}
                aria-label={t(
                  colapsada ? 'common.expandMenu' : 'common.collapseMenu',
                )}
                className="rounded-md p-1 text-sidebar-muted transition-colors hover:text-sidebar-foreground"
              >
                {colapsada ? (
                  <PanelLeft className="h-4 w-4" />
                ) : (
                  <PanelLeftClose className="h-4 w-4" />
                )}
              </button>
            </Dica>
          }
        />
      </aside>
    </>
  )
}

function ConteudoDaSidebar({
  accounts,
  currentAccountId,
  onSelectAccount,
  counts,
  colapsada,
  onNavigate,
  fechamento,
}: {
  accounts: readonly AccountSummary[]
  currentAccountId: string | null
  onSelectAccount: (accountId: string) => void
  counts?: Partial<Record<NonNullable<NavItem['badge']>, number>>
  colapsada: boolean
  onNavigate: () => void
  fechamento: ReactNode
}) {
  const { t } = useTranslation()
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  })
  const currentAccount = accounts.find(
    (account) => account.id === currentAccountId,
  )

  return (
    <>
      <div
        className={cn(
          'flex items-center gap-2.5 px-3.5 pb-2.5 pt-3.5',
          colapsada && 'flex-col gap-2 px-0',
        )}
      >
        <span className="flex h-[26px] w-[26px] items-center justify-center rounded-[7px] bg-brand text-body font-extrabold leading-none text-brand-foreground">
          {t('common.appName').charAt(0)}
        </span>
        {colapsada ? null : (
          <span className="flex-1 truncate text-headline font-bold tracking-tight text-sidebar-foreground">
            {t('common.appName')}
          </span>
        )}
        {fechamento}
      </div>

      <AccountSwitcher
        accounts={accounts}
        currentAccountId={currentAccountId}
        onSelect={(id) => {
          onSelectAccount(id)
          onNavigate()
        }}
        onNavigate={onNavigate}
        compacto={colapsada}
      />

      <nav
        className={cn(
          'flex flex-1 flex-col gap-0.5 overflow-y-auto px-3 pb-3 pt-3 scrollbar-thin',
          colapsada && 'px-2',
        )}
      >
        {colapsada ? null : (
          <SectionLabel>{t('nav.groupGeneral')}</SectionLabel>
        )}
        {GENERAL_NAV.map((item) => (
          <SidebarLink
            key={item.key}
            item={item}
            pathname={pathname}
            colapsada={colapsada}
            onNavigate={onNavigate}
          />
        ))}

        {colapsada ? (
          <div aria-hidden className="mx-1 my-2 h-px shrink-0 bg-sidebar-border" />
        ) : (
          <SectionLabel className="pt-3">
            {t('nav.groupAccount', {
              name: currentAccount?.name ?? t('common.none'),
            })}
          </SectionLabel>
        )}
        {ACCOUNT_NAV.map((item) => (
          <SidebarLink
            key={item.key}
            item={item}
            pathname={pathname}
            {...(item.badge && counts?.[item.badge] !== undefined
              ? { count: counts[item.badge] }
              : {})}
            colapsada={colapsada}
            onNavigate={onNavigate}
          />
        ))}
      </nav>
    </>
  )
}

function SectionLabel({
  children,
  className,
}: {
  children: ReactNode
  className?: string
}) {
  return (
    // shrink-0: `truncate` põe overflow hidden, e num flex em coluna isso
    // deixa o rótulo encolher até sumir quando a janela é baixa — a lista
    // tem de rolar, não esmagar.
    <div
      className={cn(
        'shrink-0 truncate px-2.5 pb-1.5 text-caption font-medium text-sidebar-section',
        className,
      )}
    >
      {children}
    </div>
  )
}

function SidebarLink({
  item,
  pathname,
  count,
  colapsada,
  onNavigate,
}: {
  item: NavItem
  pathname: string
  count?: number | undefined
  colapsada: boolean
  onNavigate: () => void
}) {
  const { t } = useTranslation()
  const Icon = item.icon
  const active = pathname === item.to || pathname.startsWith(`${item.to}/`)

  const link = (
    <Link
      to={item.to}
      onClick={onNavigate}
      aria-current={active ? 'page' : undefined}
      className={cn(
        'relative flex shrink-0 items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-callout font-medium transition-colors',
        colapsada && 'justify-center px-0 py-2',
        active
          ? 'bg-sidebar-accent font-semibold text-sidebar-foreground'
          : 'text-sidebar-muted hover:bg-sidebar-accent hover:text-sidebar-foreground',
      )}
    >
      <Icon className="h-[15px] w-[15px] flex-none" />
      {colapsada ? (
        // Recolhida não tem lugar para número: o ponto avisa que há pendência
        // e a dica diz o quê.
        count && count > 0 ? (
          <span
            aria-hidden
            className={cn(
              'absolute right-1.5 top-1.5 h-1.5 w-1.5 rounded-full',
              item.badge === 'notificacoes' ? 'bg-destructive' : 'bg-warning',
            )}
          />
        ) : null
      ) : (
        <>
          <span className="flex-1 truncate">{t(`nav.${item.labelKey}`)}</span>
          {/*
            Lacuna 4: no v1 o badge era `OQ ? 0 : unread` — em produção sempre
            zero. Aqui só some quando realmente não há nada.
          */}
          {count && count > 0 ? (
            <span
              className={cn(
                'flex h-[18px] min-w-[18px] items-center justify-center rounded-full px-1.5 text-caption font-semibold tabular-nums',
                item.badge === 'notificacoes'
                  ? 'bg-destructive text-destructive-foreground'
                  : 'bg-warning text-warning-foreground',
              )}
            >
              {count > 99 ? '99+' : count}
            </span>
          ) : null}
        </>
      )}
    </Link>
  )

  if (!colapsada) return link
  return <Dica texto={t(`nav.${item.labelKey}`)}>{link}</Dica>
}
