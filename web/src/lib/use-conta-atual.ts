import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import type { Account } from '@/api/gen/model'
import { dados } from '@/api/unwrap'
import { useResolvedAccountId } from '@/lib/use-account-id'

/**
 * A conta ativa inteira (não só o id): o que as telas usam para decidir o que
 * mostrar pelo `mode` — uma conta `solo` (só WhatsApp) não tem Kommo, e exibir
 * seção de sync ou badge de sincronização para ela é oferecer um recurso que
 * só devolve "not_configured".
 */
export function useContaAtual(): Account | undefined {
  const contasQuery = useListAccounts()
  const accountId = useResolvedAccountId()
  return dados(contasQuery.data)?.find((c) => c.id === accountId)
}

/**
 * Conta ativa é solo (sem Kommo)? `false` enquanto a lista carrega — na dúvida
 * a UI mostra o estado completo e some com o que não se aplica quando o dado
 * chega, em vez de piscar o layout reduzido para contas Kommo.
 */
export function useContaSolo(): boolean {
  return useContaAtual()?.mode === 'solo'
}
