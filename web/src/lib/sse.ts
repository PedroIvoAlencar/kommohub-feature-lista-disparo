import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'

import { getListAutomationsQueryKey } from '@/api/gen/endpoints/automations/automations'
import { getListCadencesQueryKey } from '@/api/gen/endpoints/cadences/cadences'
import {
  getGetConversationQueryKey,
  getListConversationsQueryKey,
  getListConversationStageHistoryQueryKey,
  getListConversationThreadsQueryKey,
  getListMessagesQueryKey,
} from '@/api/gen/endpoints/conversations/conversations'
import { getGetOverviewQueryKey } from '@/api/gen/endpoints/dashboard/dashboard'
import { issueStreamTicket } from '@/api/gen/endpoints/events/events'
import {
  getListIntegrationAccountsQueryKey,
  getListIntegrationsQueryKey,
} from '@/api/gen/endpoints/integrations/integrations'
import {
  getGetLeadImportQueryKey,
  getListLeadImportRowsQueryKey,
  getListLeadImportsQueryKey,
} from '@/api/gen/endpoints/lead-imports/lead-imports'
import { getListNotificationsQueryKey } from '@/api/gen/endpoints/notifications/notifications'
import { getGetSettingsQueryKey } from '@/api/gen/endpoints/settings/settings'
import { IntegrationSlug } from '@/api/gen/model'

/**
 * ── Tempo real ───────────────────────────────────────────────────────────────
 *
 * Lacuna 16 do PLANO-V2: o v1 não tem tempo real nenhum — nem polling, nem
 * WebSocket. O inbox só atualiza quando você troca de conversa.
 *
 * A v2 publica eventos no Redis e faz fanout por SSE (§4.2). Aqui do lado do
 * cliente a regra é uma só: **o evento não carrega o estado, ele invalida o
 * cache**. O TanStack Query refaz o fetch pela mesma rota que a tela já usa, e
 * não existe um segundo caminho de dados para divergir do primeiro.
 *
 * Autenticação: `EventSource` não aceita cabeçalhos, então não dá para mandar
 * `Authorization`. O endpoint SSE autentica pelo cookie de sessão (mesmo
 * domínio, `withCredentials`) — nunca por token na query string, que vaza em
 * log de proxy e em `Referer`.
 *
 * Reconexão: o `GET /accounts/{id}/events` reenvia os eventos perdidos a partir
 * do `Last-Event-ID`. Quem manda esse cabeçalho é o próprio `EventSource` na
 * reconexão nativa — e só nela. Por isso a regra abaixo: quando o browser já
 * está tentando de novo (`readyState === CONNECTING`), NÃO fechamos o socket;
 * só assumimos o backoff quando ele desiste (`CLOSED`). Fechar cedo demais
 * troca um replay correto por um buraco no histórico.
 */

export type StreamStatus = 'connecting' | 'open' | 'closed'

/** Eventos emitidos pela API. `type` vem no campo `event:` do SSE. */
export interface StreamEvent {
  type: string
  accountId: string
  payload: unknown
}

/**
 * Mapa evento → chaves de query a invalidar.
 *
 * As chaves são as GERADAS pelo orval (string única com barras) — prefixo casa
 * por subárvore, então a chave sem params invalida a lista com qualquer
 * combinação de filtros. Chave escrita à mão aqui foi o bug original: o mapa
 * antigo falava `['accounts', id, ...]` e nunca casava com nada.
 */
type InvalidationMap = Record<
  string,
  (
    accountId: string,
    conversationId: string | null,
    payload: unknown,
  ) => readonly (readonly unknown[])[]
>

/**
 * Tipos de evento de `GET /api/accounts/{id}/events`.
 *
 * Os cinco primeiros estão no enum `SseEventType` de `api/openapi.yaml`.
 * `usage.updated` (custo de OpenAI por conta, lacuna 8) já é emitido pela API
 * mas ainda não foi para a spec — quando entrar, troque esta constante pelo
 * enum gerado em `src/api/gen/model` e o drift deixa de ser possível.
 */
export const STREAM_EVENT_TYPES = [
  'message.created',
  'conversation.updated',
  'notification.created',
  'whatsapp.status',
  'automation.run',
  'usage.updated',
  'lead_import.updated',
  'integration.updated',
] as const

export type StreamEventType = (typeof STREAM_EVENT_TYPES)[number]

const DEFAULT_INVALIDATIONS: InvalidationMap = {
  // Mensagem nova: a thread da conversa, a lista do inbox e os números do dia.
  'message.created': (a, conv) => [
    ...(conv ? [getListMessagesQueryKey(a, conv), getListConversationThreadsQueryKey(a, conv)] : []),
    getListConversationsQueryKey(a),
    getListNotificationsQueryKey(a),
    getGetOverviewQueryKey(a),
  ],
  // Pausa/retomada da IA, handoff, troca de etapa, contador de não lidas.
  // Numa integração, também o estado dos fios (a pergunta respondida, encerrada).
  'conversation.updated': (a, conv) => [
    ...(conv
      ? [
          getGetConversationQueryKey(a, conv),
          getListConversationThreadsQueryKey(a, conv),
          getListConversationStageHistoryQueryKey(a, conv),
        ]
      : []),
    getListConversationsQueryKey(a),
    getGetOverviewQueryKey(a),
  ],
  'notification.created': (a) => [getListNotificationsQueryKey(a), getGetOverviewQueryKey(a)],
  // Reconexão de WhatsApp e status do Kommo vivem no payload de settings.
  'whatsapp.status': (a) => [getGetSettingsQueryKey(a), getGetOverviewQueryKey(a)],
  'automation.run': (a) => [getListAutomationsQueryKey(a), getListCadencesQueryKey(a)],
  // Uma conta conectada numa integração mudou (conectou, expirou, foi
  // desconectada): o catálogo e a lista de contas de cada integração.
  'integration.updated': (a) => [
    getListIntegrationsQueryKey(a),
    ...Object.values(IntegrationSlug).map((slug) => getListIntegrationAccountsQueryKey(a, slug)),
  ],
  // Custo de OpenAI por conta (lacuna 8): dashboard e configurações.
  'usage.updated': (a) => [getGetOverviewQueryKey(a), getGetSettingsQueryKey(a)],
  // Um lote da importação terminou: o progresso, o histórico e o quadro (os
  // leads novos entram nele na hora). Um evento por lote, nunca por lead.
  'lead_import.updated': (a, _conv, payload) => {
    const importId = campoDoPayload(payload, 'import_id')
    return [
      getListLeadImportsQueryKey(a),
      ...(importId
        ? [getGetLeadImportQueryKey(a, importId), getListLeadImportRowsQueryKey(a, importId)]
        : []),
      getListConversationsQueryKey(a),
    ]
  },
}

/** Um id do `data` do evento (`conversation_id`, `import_id`), se veio. */
function campoDoPayload(payload: unknown, campo: string): string | null {
  if (payload && typeof payload === 'object' && campo in payload) {
    const id = (payload as Record<string, unknown>)[campo]
    if (typeof id === 'string' && id !== '') return id
  }
  return null
}

/** O `data` dos eventos carrega `conversation_id` quando o evento é de conversa. */
function conversaDoPayload(payload: unknown): string | null {
  return campoDoPayload(payload, 'conversation_id')
}

const BASE_DELAY_MS = 1_000
const MAX_DELAY_MS = 30_000

/**
 * Depois de tantas falhas SEGUIDAS, paramos de insistir. Uma recusa constante
 * (401 — o SSE ainda não autentica por cookie; 501 — endpoint não implementado)
 * não sara com retry: cada tentativa só suja o log do servidor e o console.
 * `reconnect()` (o botão da UI) zera o contador e tenta de novo.
 */
const MAX_TENTATIVAS = 5

/** Backoff exponencial com jitter — evita rebanho quando a API volta. */
function backoffDelay(attempt: number): number {
  const exponential = Math.min(BASE_DELAY_MS * 2 ** attempt, MAX_DELAY_MS)
  return exponential * (0.5 + Math.random() * 0.5)
}

export interface UseEventStreamOptions {
  /** Sem conta selecionada não há stream. */
  accountId: string | null
  enabled?: boolean
  /** Invalidação extra, mesclada com a padrão. */
  invalidations?: InvalidationMap
  onEvent?: (event: StreamEvent) => void
}

export interface EventStreamHandle {
  status: StreamStatus
  /** Quantas reconexões seguidas falharam — a UI usa para avisar. */
  retries: number
  reconnect: () => void
}

export function useEventStream({
  accountId,
  enabled = true,
  invalidations,
  onEvent,
}: UseEventStreamOptions): EventStreamHandle {
  const queryClient = useQueryClient()
  const [status, setStatus] = useState<StreamStatus>('closed')
  const [retries, setRetries] = useState(0)

  const sourceRef = useRef<EventSource | null>(null)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const attemptRef = useRef(0)
  const onEventRef = useRef(onEvent)
  const invalidationsRef = useRef(invalidations)

  // Callbacks trocam a cada render; a conexão não pode reabrir por isso.
  useEffect(() => {
    onEventRef.current = onEvent
    invalidationsRef.current = invalidations
  }, [onEvent, invalidations])

  const [manualNonce, setManualNonce] = useState(0)
  const reconnect = useCallback(() => {
    attemptRef.current = 0
    setManualNonce((n) => n + 1)
  }, [])

  useEffect(() => {
    // Sem conta ou desligado não abrimos nada — e não mexemos em estado aqui:
    // o status "closed" é derivado no retorno do hook, não escrito no efeito.
    if (!enabled || !accountId) return

    let disposed = false

    const clearTimer = () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current)
        timerRef.current = null
      }
    }

    const invalidateFor = (type: string, payload: unknown) => {
      const table = { ...DEFAULT_INVALIDATIONS, ...invalidationsRef.current }
      const resolve = table[type]
      if (!resolve) return
      for (const queryKey of resolve(accountId, conversaDoPayload(payload), payload)) {
        void queryClient.invalidateQueries({ queryKey: queryKey as unknown[] })
      }
    }

    const handle = (type: string) => (raw: MessageEvent<string>) => {
      let payload: unknown = null
      try {
        payload = raw.data ? JSON.parse(raw.data) : null
      } catch {
        // Evento sem corpo JSON (heartbeat, por exemplo): segue o baile.
      }
      const event: StreamEvent = { type, accountId, payload }
      onEventRef.current?.(event)
      invalidateFor(type, payload)
    }

    const connect = () => {
      if (disposed) return
      setStatus('connecting')
      // O bilhete grava o cookie kh_stream (o EventSource não manda header).
      // A chamada passa pelo apiFetch, que renova a sessão num 401 — então um
      // bilhete emitido aqui é sempre de token fresco. Se falhar, conectamos
      // assim mesmo: o 401 do stream cai no backoff normal.
      void issueStreamTicket(accountId)
        .catch(() => null)
        .then(() => {
          if (!disposed) abrir()
        })
    }

    const abrir = () => {
      const source = new EventSource(
        `/api/accounts/${encodeURIComponent(accountId)}/events`,
        { withCredentials: true },
      )
      sourceRef.current = source

      source.onopen = () => {
        if (disposed) return
        attemptRef.current = 0
        setRetries(0)
        setStatus('open')
        // (Re)conectou: sem replay no servidor, o que passou no meio se perdeu.
        // Revalida tudo desta conta — as chaves do orval começam com a URL, e
        // prefixo de string não é subárvore, então o casamento é por predicado.
        void queryClient.invalidateQueries({
          predicate: (q) =>
            typeof q.queryKey[0] === 'string' &&
            (q.queryKey[0] as string).startsWith(`/accounts/${accountId}/`),
        })
      }

      // Evento sem `event:` nomeado.
      source.onmessage = handle('message')

      const subscribed = new Set([
        ...STREAM_EVENT_TYPES,
        ...Object.keys(invalidationsRef.current ?? {}),
      ])
      for (const type of subscribed) {
        source.addEventListener(type, handle(type) as EventListener)
      }

      source.onerror = () => {
        if (disposed) return
        setStatus('connecting')

        // O browser já está reconectando sozinho: ele reenvia o Last-Event-ID
        // e a API faz o replay. Sair do caminho é o comportamento correto.
        if (source.readyState === EventSource.CONNECTING) return

        // Aqui o EventSource desistiu de vez. Assumimos o backoff.
        source.close()
        sourceRef.current = null

        const attempt = attemptRef.current
        attemptRef.current = attempt + 1
        setRetries(attempt + 1)

        // Recusa persistente: desistimos até o usuário pedir de novo.
        if (attempt + 1 >= MAX_TENTATIVAS) {
          setStatus('closed')
          return
        }

        clearTimer()
        timerRef.current = setTimeout(connect, backoffDelay(attempt))
      }
    }

    connect()

    return () => {
      disposed = true
      clearTimer()
      sourceRef.current?.close()
      sourceRef.current = null
    }
  }, [accountId, enabled, manualNonce, queryClient])

  return {
    // Derivado, não estado: sem conta selecionada o stream está fechado por
    // definição, e não precisamos de um render extra para dizer isso.
    status: enabled && accountId ? status : 'closed',
    retries,
    reconnect,
  }
}
