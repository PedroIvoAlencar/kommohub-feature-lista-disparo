import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  useListListaDeDisparo,
  getListListaDeDisparoQueryKey,
  updateListaDeDisparoItem,
  deleteListaDeDisparoItem,
  setListaDeDisparoItemVerificado,
  setListaDeDisparoItemDisparado,
} from '@/api/gen/endpoints/lista-disparo/lista-disparo'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import type { ListaDeDisparoSearch } from '@/routes/search'
import type { ListaDeDisparoPatch } from './schema'

function filtroDaUrl(f: ListaDeDisparoSearch['filtro']) {
  switch (f) {
    case 'nao_disparados': return { disparado: false }
    case 'disparados': return { disparado: true }
    case 'nao_verificados': return { verificado: false }
    case 'verificados': return { verificado: true }
    default: return {}
  }
}

export function useListaDeDisparo(accountId: string | null, search: ListaDeDisparoSearch) {
  const params = {
    q: search.q,
    ...filtroDaUrl(search.filtro),
    so_com_observacao: search.aba === 'observacao' ? true : undefined,
    page: search.page,
    per_page: 50,
  }
  return useListListaDeDisparo(accountId ?? '', params, {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
}

export function useMarcarVerificado(accountId: string | null) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, verificado }: { id: string; verificado: boolean }) =>
      setListaDeDisparoItemVerificado(accountId ?? '', id, { verificado }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: getListListaDeDisparoQueryKey(accountId ?? '', {}) }),
  })
}

export function useMarcarDisparado(accountId: string | null) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, disparado }: { id: string; disparado: boolean }) =>
      setListaDeDisparoItemDisparado(accountId ?? '', id, { disparado }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: getListListaDeDisparoQueryKey(accountId ?? '', {}) }),
  })
}

export function useApagarListaDeDisparo(accountId: string | null) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteListaDeDisparoItem(accountId ?? '', id, { confirm: true }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: getListListaDeDisparoQueryKey(accountId ?? '', {}) }),
  })
}

export function useAtualizarListaDeDisparo(accountId: string | null) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: ListaDeDisparoPatch }) =>
      updateListaDeDisparoItem(accountId ?? '', id, body),
    onSuccess: () => void qc.invalidateQueries({ queryKey: getListListaDeDisparoQueryKey(accountId ?? '', {}) }),
  })
}