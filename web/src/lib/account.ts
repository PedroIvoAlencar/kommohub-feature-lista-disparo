import { create } from 'zustand'
import { persist } from 'zustand/middleware'

/**
 * Estado de UI mínimo (PLANO-V2 §4.3): qual conta está selecionada.
 *
 * Só o ID vai para `localStorage` — o nome, o subdomínio e o status vêm sempre
 * do servidor via TanStack Query. Guardar o objeto inteiro foi o que fez o v1
 * mostrar dados de conta desatualizados depois de um rename.
 *
 * A chave `kh_current_account` é a mesma do v1, de propósito: quem já usa o
 * painel antigo não perde a seleção ao migrar.
 */

interface AccountState {
  currentAccountId: string | null
  setCurrentAccountId: (accountId: string | null) => void
}

export const useAccountStore = create<AccountState>()(
  persist(
    (set) => ({
      currentAccountId: null,
      setCurrentAccountId: (accountId) => set({ currentAccountId: accountId }),
    }),
    {
      name: 'kh_current_account',
      partialize: (state) => ({ currentAccountId: state.currentAccountId }),
    },
  ),
)

export function useCurrentAccountId(): string | null {
  return useAccountStore((state) => state.currentAccountId)
}
