import type { ListConversationsParams } from '@/api/gen/model'
import {
  CARTEIRA_SEM_DONO,
  CARTEIRA_TODOS,
} from '@/components/conversas/lista-conversas'
import type { ConversaStatusFiltro } from '@/routes/search'

/** Conversas por página no inbox. O servidor pagina; a lista só pede. */
export const CONVERSAS_POR_PAGINA = 25

/** Mensagens por lote na thread. 27 mil mensagens não cabem numa resposta. */
export const MENSAGENS_POR_LOTE = 50

/**
 * Traduz o filtro da URL para os parâmetros de `GET /conversations`.
 *
 * O vocabulário dos dois lados não é o mesmo, e de propósito: a URL fala a
 * língua do operador (`sem_resposta`), o contrato fala a do modelo
 * (`ConversationStatus`). O ponto que importa é que a tradução aconteça **aqui,
 * indo para a query**, e não depois, filtrando no cliente a lista já baixada —
 * essa era a lacuna 17.
 *
 * `sem_resposta` não tem status equivalente no contrato: a conversa em que
 * ninguém respondeu é a que tem mensagem do lead não lida, ou seja
 * `unread_only`.
 */
export function paramsDoFiltroDeStatus(
  filtro: ConversaStatusFiltro,
): Pick<ListConversationsParams, 'status' | 'unread_only'> {
  switch (filtro) {
    case 'ia_ativa':
      return { status: ['ai'] }
    case 'com_humano':
      return { status: ['human'] }
    case 'handoff':
      return { status: ['handoff'] }
    case 'encerrada':
      return { status: ['closed'] }
    case 'sem_resposta':
      return { unread_only: true }
    case 'todas':
      return {}
  }
}

/**
 * Traduz a carteira escolhida na URL para os parâmetros da query.
 *
 * As sentinelas do seletor morrem aqui: "todos" vira ausência de filtro e
 * "sem dono" vira `unassigned`. O servidor nunca recebe um id inventado —
 * qualquer outro valor é tratado como id de responsável, e um id inexistente
 * devolve lista vazia (que é a verdade), não a conta inteira.
 */
export function paramsDaCarteira(
  responsavel: string | undefined,
): Pick<ListConversationsParams, 'assignee_user_id' | 'unassigned'> {
  if (!responsavel || responsavel === CARTEIRA_TODOS) return {}
  if (responsavel === CARTEIRA_SEM_DONO) return { unassigned: true }
  return { assignee_user_id: responsavel }
}
