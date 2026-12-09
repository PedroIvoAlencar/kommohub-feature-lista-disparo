import { Link, useRouterState } from '@tanstack/react-router'
import { Bell, ChevronRight, LogOut, Menu, RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { chaveDoBreadcrumb, GENERAL_PATHS } from '@/components/layout/navigation'
import { Badge } from '@/components/ui/badge'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Dica } from '@/components/ui/tooltip'
import type { StreamStatus } from '@/lib/sse'
import { useTheme, type Theme } from '@/lib/theme'
import { cn, initials } from '@/lib/utils'

export type KommoStatus = 'ok' | 'none' | 'invalid' | 'unreachable'

export interface TopbarUser {
  name: string
  email: string
  /** Papel na conta selecionada, já traduzido; null enquanto não carregou. */
  role: string | null
}

export interface TopbarProps {
  accountName: string | null
  /** null = conta solo, sem Kommo: não há selo a mostrar. */
  kommoStatus: KommoStatus | null
  unreadCount: number
  streamStatus: StreamStatus
  /** Religa o tempo real quando a conexão caiu. */
  onReconnect: () => void
  user: TopbarUser | null
  onLogout: () => void
  onOpenMenu: () => void
}

/** Rótulo do chip do Kommo — porte direto do bloco de status do v1. */
function kommoLabelKey(status: KommoStatus) {
  switch (status) {
    case 'ok':
      return 'status.kommoConnected' as const
    case 'invalid':
      return 'status.kommoInvalid' as const
    case 'unreachable':
      return 'status.kommoUnreachable' as const
    case 'none':
      return 'status.kommoNone' as const
    default:
      return 'status.kommoError' as const
  }
}

export function Topbar({
  accountName,
  kommoStatus,
  unreadCount,
  streamStatus,
  onReconnect,
  user,
  onLogout,
  onOpenMenu,
}: TopbarProps) {
  const { t } = useTranslation()
  const { theme, setTheme } = useTheme()
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  })

  const screenKey = chaveDoBreadcrumb(pathname)
  const scope = GENERAL_PATHS.has(pathname)
    ? t('nav.groupGeneral')
    : (accountName ?? t('common.none'))

  return (
    <header className="flex h-[52px] flex-none items-center gap-2 border-b border-border bg-background px-3 sm:gap-3 sm:px-5">
      <button
        type="button"
        onClick={onOpenMenu}
        aria-label={t('common.openMenu')}
        className="-ml-1 rounded-md p-2 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground lg:hidden"
      >
        <Menu className="h-[18px] w-[18px]" />
      </button>

      <nav
        aria-label="breadcrumb"
        className="flex min-w-0 items-center gap-1.5 text-callout"
      >
        {/* O escopo some em telas estreitas: sobra o nome da tela. */}
        <span className="hidden truncate text-muted-foreground sm:inline">
          {scope}
        </span>
        <ChevronRight
          aria-hidden
          className="hidden h-3.5 w-3.5 flex-none text-muted-foreground/60 sm:inline"
        />
        <span className="truncate font-semibold text-foreground">
          {screenKey ? t(`nav.${screenKey}`) : t('common.appName')}
        </span>
      </nav>

      <div className="flex-1" />

      {/*
        Chip de status do Kommo. No v1 ele vinha de um `getSettings` completo
        disparado a cada troca de conta só para ler `kommo_status` (lacuna 18);
        aqui o valor chega por props e é revalidado pelo evento `whatsapp.status`
        do SSE.
      */}
      {kommoStatus ? (
        <Badge
          dot
          tone={kommoStatus === 'ok' ? 'success' : 'destructive'}
          className="hidden sm:inline-flex"
        >
          {t(kommoLabelKey(kommoStatus))}
        </Badge>
      ) : null}

      {/*
        Tempo real — o v1 não tinha nenhum. Conectado é um ponto discreto;
        caído vira um botão que religa, em vez de um ponto cinza que ninguém
        sabia o que significava.
      */}
      {streamStatus === 'closed' ? (
        <button
          type="button"
          onClick={onReconnect}
          className="flex items-center gap-1.5 rounded-md border border-input px-2 py-1 text-caption font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <RefreshCw className="h-3 w-3" />
          {t('status.streamReconnect')}
        </button>
      ) : (
        <Dica
          texto={t(
            streamStatus === 'open'
              ? 'status.streamOpen'
              : 'status.streamConnecting',
          )}
        >
          <span
            tabIndex={-1}
            className={cn(
              'h-2 w-2 flex-none rounded-full',
              streamStatus === 'open' && 'bg-success',
              streamStatus === 'connecting' && 'animate-pulse bg-warning',
            )}
          >
            <span className="sr-only">
              {streamStatus === 'open'
                ? t('status.streamOpen')
                : t('status.streamConnecting')}
            </span>
          </span>
        </Dica>
      )}

      <Link
        to="/notificacoes"
        aria-label={t('nav.notifications')}
        className="relative flex h-8 w-8 items-center justify-center rounded-lg border border-border text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
      >
        <Bell className="h-[15px] w-[15px]" />
        {unreadCount > 0 ? (
          <span className="absolute -right-1 -top-1 flex h-[15px] min-w-[15px] items-center justify-center rounded-full bg-destructive px-1 text-caption font-bold text-destructive-foreground">
            {unreadCount > 99 ? '99+' : unreadCount}
          </span>
        ) : null}
      </Link>

      {/*
        Menu do usuário: identidade, aparência e saída num lugar só. A troca
        de tema morava num botão sol/lua que escondia a opção "Sistema" — e
        aparência trocada às pressas não é ação de barra principal.
      */}
      <DropdownMenu>
        <DropdownMenuTrigger
          aria-label={t('common.userMenu')}
          className="flex h-8 w-8 items-center justify-center rounded-full bg-primary text-caption font-bold text-primary-foreground"
        >
          {user ? initials(user.name) : '…'}
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-60">
          {user ? (
            <div className="px-2.5 py-2">
              <p className="truncate text-callout font-semibold">{user.name}</p>
              <p className="truncate text-caption text-muted-foreground">
                {user.email}
              </p>
              {user.role ? (
                <p className="mt-0.5 text-caption text-muted-foreground">
                  {user.role}
                </p>
              ) : null}
            </div>
          ) : null}
          <DropdownMenuSeparator />
          <DropdownMenuLabel>{t('common.theme')}</DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={theme}
            onValueChange={(value) => setTheme(value as Theme)}
          >
            <DropdownMenuRadioItem value="system">
              {t('common.themeSystem')}
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="light">
              {t('common.themeLight')}
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="dark">
              {t('common.themeDark')}
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={onLogout}>
            <LogOut className="h-4 w-4" />
            {t('common.logout')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </header>
  )
}
