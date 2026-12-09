import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import { dados } from '@/api/unwrap'
import { useCurrentAccountId } from '@/lib/account'

/**
 * Resolve a conta ativa igual em toda tela: o seletor do painel, com a primeira
 * conta como fallback para quem entra por deep link antes de escolher. Devolve
 * `null` enquanto a lista de contas não chegou — as telas usam isso para
 * segurar as queries (`enabled: accountId !== null`).
 */
export function useResolvedAccountId(): string | null {
  const contasQuery = useListAccounts()
  const atual = useCurrentAccountId()
  return atual ?? dados(contasQuery.data)?.[0]?.id ?? null
}
