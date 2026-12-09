import { createRoute, Outlet, redirect } from '@tanstack/react-router'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import { useGetMyPermissions } from '@/api/gen/endpoints/auth/auth'
import { useListConversations } from '@/api/gen/endpoints/conversations/conversations'
import { useListNotifications } from '@/api/gen/endpoints/notifications/notifications'
import type { Account } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import type { AccountSummary } from '@/components/layout/account-switcher'
import { Sidebar } from '@/components/layout/sidebar'
import {
  Topbar,
  type KommoStatus,
  type TopbarUser,
} from '@/components/layout/topbar'
import { useAccountStore } from '@/lib/account'
import { authStore, bootstrapSession, logout } from '@/lib/auth'
import { useEventStream } from '@/lib/sse'
import { rootRoute } from '@/routes/root'

/** kommo_status do contrato → o que o switcher/topbar desenham. */
function paraAccountSummary(a: Account): AccountSummary {
  return {
    id: a.id,
    name: a.name,
    subdomain: a.subdomain ?? null,
    kommoStatus: a.kommo_status === 'not_configured' ? 'none' : a.kommo_status,
    solo: a.mode === 'solo',
    color: a.color ?? null,
  }
}

/**
 * Layout `_panel`: rota sem path (`id`), então as filhas ficam em `/dashboard`,
 * `/contas`, … exatamente como no v1 — a URL não muda na migração.
 */
export const panelRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: '_panel',
  beforeLoad: async ({ location }) => {
    // Access token vive só em memória: numa carga fria ele não existe ainda.
    // `bootstrapSession` troca o cookie httpOnly de refresh por um access novo.
    if (!authStore.isAuthenticated()) {
      const session = await bootstrapSession()
      if (!session) {
        throw redirect({
          to: '/login',
          search: { redirect: location.href },
        })
      }
    }
  },
  component: PanelLayout,
})

function PanelLayout() {
  const { t } = useTranslation()
  const [menuOpen, setMenuOpen] = useState(false)
  const currentAccountId = useAccountStore((state) => state.currentAccountId)
  const setCurrentAccountId = useAccountStore(
    (state) => state.setCurrentAccountId,
  )

  // Contas reais do usuário para o seletor do painel.
  const accountsQuery = useListAccounts()
  const accounts = useMemo<readonly AccountSummary[]>(
    () => (dados(accountsQuery.data) ?? []).map(paraAccountSummary),
    [accountsQuery.data],
  )
  const currentAccount =
    accounts.find((account) => account.id === currentAccountId) ?? accounts[0]
  // Conta solo não tem Kommo por escolha: o selo vermelho "não conectado"
  // seria um alarme falso em toda tela. Só aparece para quem usa o Kommo.
  const kommoStatus: KommoStatus | null =
    currentAccount?.solo ? null : (currentAccount?.kommoStatus ?? 'none')

  // Contador de não lidas da conta corrente, para o selo do sino.
  const notifQuery = useListNotifications(
    currentAccount?.id ?? '',
    {},
    {
      query: {
        enabled: currentAccount !== undefined,
        retry: tentarSalvoNaoImplementado,
      },
    },
  )
  const unreadCount = dados(notifQuery.data)?.unread_total ?? 0

  // Quem sou eu e qual o meu papel na conta selecionada, para o menu do
  // usuário. É a mesma consulta de permissões que o resto do painel já faz.
  const permsQuery = useGetMyPermissions()
  const perms = dados(permsQuery.data)
  // `name`/`email` são novos no contrato: se o painel for ao ar antes da API,
  // eles chegam vazios — e o menu não pode derrubar a barra superior por isso.
  const user: TopbarUser | null = perms
    ? {
        name: perms.name ?? '',
        email: perms.email ?? '',
        role: perms.is_super_admin
          ? t('common.roles.super')
          : (() => {
              const papel = perms.accounts.find(
                (a) => a.account_id === currentAccount?.id,
              )?.role
              return papel ? t(`common.roles.${papel}`) : null
            })(),
      }
    : null

  // Conversas à espera de um humano: é o número que a barra lateral mostra.
  // per_page 1 porque só o `total` interessa; o SSE invalida a cada evento.
  const handoffQuery = useListConversations(
    currentAccount?.id ?? '',
    { status: ['handoff'], per_page: 1 },
    {
      query: {
        enabled: currentAccount !== undefined,
        retry: tentarSalvoNaoImplementado,
      },
    },
  )
  const handoffCount = dados(handoffQuery.data)?.total ?? 0

  // Tempo real: um EventSource por conta selecionada (lacuna 16).
  const stream = useEventStream({
    accountId: currentAccountId,
    enabled: currentAccountId !== null,
  })

  // Seleciona a primeira conta quando não há nenhuma escolhida — ou quando a
  // escolhida ficou OBSOLETA (vínculo removido, conta apagada): o id velho no
  // localStorage fazia toda tela responder 404 lido como "erro de acesso".
  useEffect(() => {
    if (accounts.length === 0) return
    const valida = currentAccountId !== null && accounts.some((a) => a.id === currentAccountId)
    if (!valida) {
      const first = accounts[0]
      if (first) setCurrentAccountId(first.id)
    }
  }, [currentAccountId, accounts, setCurrentAccountId])

  return (
    <div className="flex h-dvh overflow-hidden">
      <Sidebar
        accounts={accounts}
        currentAccountId={currentAccountId}
        onSelectAccount={setCurrentAccountId}
        counts={{ notificacoes: unreadCount, conversas: handoffCount }}
        open={menuOpen}
        onClose={() => setMenuOpen(false)}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        <Topbar
          accountName={currentAccount?.name ?? null}
          kommoStatus={kommoStatus}
          unreadCount={unreadCount}
          streamStatus={stream.status}
          onReconnect={stream.reconnect}
          user={user}
          onLogout={() => {
            void logout().then(() => {
              window.location.assign('/login')
            })
          }}
          onOpenMenu={() => setMenuOpen(true)}
        />
        <main className="min-w-0 flex-1 overflow-y-auto bg-canvas scrollbar-thin">
          <Outlet />
        </main>
      </div>
    </div>
  )
}
