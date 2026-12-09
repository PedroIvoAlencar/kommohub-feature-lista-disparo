import { keepPreviousData } from '@tanstack/react-query'
import { createRoute, useNavigate } from '@tanstack/react-router'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { Building2, MessagesSquare } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListAccounts } from '@/api/gen/endpoints/accounts/accounts'
import { useGetMyPermissions } from '@/api/gen/endpoints/auth/auth'
import {
  useGetConversation,
  useListAssignees,
  useListConversations,
} from '@/api/gen/endpoints/conversations/conversations'
import { useListAllStages } from '@/api/gen/endpoints/pipelines/pipelines'
import type { ConversationChannel, ListConversationsParams } from '@/api/gen/model'
import { naoImplementado, tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { FichaLead } from '@/components/conversas/ficha-lead'
import {
  CARTEIRA_TODOS,
  ListaConversas,
} from '@/components/conversas/lista-conversas'
import { ThreadConversa } from '@/components/conversas/thread-conversa'
import { EmptyState } from '@/components/ui/empty-state'
import { useCurrentAccountId } from '@/lib/account'
import {
  CONVERSAS_POR_PAGINA,
  paramsDaCarteira,
  paramsDoFiltroDeStatus,
} from '@/lib/conversas'
import { intervaloDoPeriodo } from '@/lib/date'
import { cn } from '@/lib/utils'
import { panelRoute } from '@/routes/panel'
import {
  conversasSearchSchema,
  type ConversaStatusFiltro,
  type Period,
} from '@/routes/search'

/**
 * §2.6 — o inbox de 3 colunas.
 *
 * Os filtros (busca, status, etapa, período), a página e a conversa aberta
 * ficam todos na URL. Isso resolve a lacuna 28 na tela mais usada do produto e
 * cobra a lacuna 17: como o filtro é search param, ele vai direto para a query
 * do servidor, em vez de ser aplicado no cliente sobre a lista inteira.
 *
 * Layout: lista (300px) · thread · ficha (280px). Abaixo de 1100px a ficha sai
 * de cena; abaixo de 768px lista e thread se revezam, porque duas colunas de
 * 150px não são um inbox — são dois problemas (lacuna 30).
 */
export const conversasRoute = createRoute({
  getParentRoute: () => panelRoute,
  path: '/conversas',
  validateSearch: conversasSearchSchema,
  component: ConversasPage,
})

function ConversasPage() {
  const { t } = useTranslation()
  const search = conversasRoute.useSearch()
  const navigate = useNavigate({ from: conversasRoute.fullPath })

  /*
   * A conta selecionada mora no seletor do painel. O primeiro item da lista é
   * o fallback de quem entra por link direto antes de ter escolhido conta —
   * sem isso `/conversas?conversa=<uuid>` numa aba nova abre em branco.
   */
  const contasQuery = useListAccounts()
  const contaAtual = useCurrentAccountId()
  const accountId = contaAtual ?? dados(contasQuery.data)?.[0]?.id ?? null

  // Quem está logado, para o atalho "meus leads" — o token é opaco para o
  // painel, então o id vem do servidor.
  const permissoesQuery = useGetMyPermissions(undefined, {
    query: { retry: tentarSalvoNaoImplementado },
  })
  // A equipe que pode responder por lead: os mesmos admin/operator que o
  // seletor da ficha oferece.
  const assigneesQuery = useListAssignees(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const membros = useMemo(
    () =>
      (dados(assigneesQuery.data)?.items ?? []).map((a) => ({
        user_id: a.user_id,
        name: a.name,
      })),
    [assigneesQuery.data],
  )

  // As etapas alimentam o filtro visível: `etapa` já ia ao servidor pela URL,
  // mas sem controle na tela — um link com o filtro agia invisível.
  const etapasQuery = useListAllStages(accountId ?? '', {
    query: { enabled: accountId !== null, retry: tentarSalvoNaoImplementado },
  })
  const etapas = useMemo(
    () =>
      (dados(etapasQuery.data) ?? []).map((e) => ({
        id: e.id,
        nome: e.name,
      })),
    [etapasQuery.data],
  )

  const params = useMemo<ListConversationsParams>(() => {
    const { from, to } = intervaloDoPeriodo(search.periodo)

    return {
      page: search.page,
      per_page: CONVERSAS_POR_PAGINA,
      ...(search.q ? { q: search.q } : {}),
      ...(search.etapa ? { stage_id: [search.etapa] } : {}),
      ...paramsDaCarteira(search.responsavel),
      ...paramsDoFiltroDeStatus(search.status),
      imported_waiting: search.importados,
      ...(search.canal ? { channel: search.canal } : {}),
      from,
      to,
      sort: 'last_message_desc',
    }
  }, [
    search.page,
    search.q,
    search.etapa,
    search.responsavel,
    search.status,
    search.importados,
    search.canal,
    search.periodo,
  ])

  const conversasQuery = useListConversations(accountId ?? '', params, {
    query: {
      enabled: accountId !== null,
      // Trocar de página não pode piscar esqueleto sobre a lista já lida.
      placeholderData: keepPreviousData,
      retry: tentarSalvoNaoImplementado,
      // Rede de segurança do SSE: cobre as mensagens do tick (outro processo)
      // e qualquer queda do stream. O grosso do tempo real vem dos eventos.
      refetchInterval: 60_000,
    },
  })

  const pagina = dados(conversasQuery.data)
  const itens = useMemo(() => pagina?.items ?? [], [pagina])

  /*
   * A conversa aberta quase sempre está na página carregada. Quando não está
   * — deep link para uma conversa que não casa com o filtro atual — vale um
   * GET próprio, em vez de mostrar a thread sem cabeçalho nem ficha.
   */
  const daLista = itens.find((conversa) => conversa.id === search.conversa)
  const detalheQuery = useGetConversation(
    accountId ?? '',
    search.conversa ?? '',
    {
      query: {
        enabled:
          accountId !== null && search.conversa !== undefined && !daLista,
        retry: tentarSalvoNaoImplementado,
      },
    },
  )
  const conversaAberta = daLista ?? dados(detalheQuery.data)

  const irPara = useCallback(
    (
      alteracao: (anterior: typeof search) => Partial<typeof search>,
      opcoes?: { manterPagina?: boolean },
    ) => {
      void navigate({
        search: (anterior) => ({
          ...anterior,
          ...(opcoes?.manterPagina ? {} : { page: 1 }),
          ...alteracao(anterior),
        }),
        replace: true,
      })
    },
    [navigate],
  )

  const aoBuscar = useCallback(
    (texto: string) => irPara(() => ({ q: texto === '' ? undefined : texto })),
    [irPara],
  )

  const aoTrocarStatus = useCallback(
    (status: ConversaStatusFiltro) => irPara(() => ({ status })),
    [irPara],
  )

  const aoTrocarPeriodo = useCallback(
    (periodo: Period) => irPara(() => ({ periodo })),
    [irPara],
  )

  const aoTrocarResponsavel = useCallback(
    // A sentinela de "todos" some da URL: filtro em estado padrão não merece
    // sujar o link que a pessoa copia.
    (valor: string) =>
      irPara(() => ({
        responsavel: valor === CARTEIRA_TODOS ? undefined : valor,
      })),
    [irPara],
  )

  const aoTrocarEtapa = useCallback(
    (etapa: string | undefined) => irPara(() => ({ etapa })),
    [irPara],
  )

  const aoTrocarImportados = useCallback(
    (importados: boolean) => irPara(() => ({ importados: importados || undefined })),
    [irPara],
  )

  const aoTrocarCanal = useCallback(
    (canal: ConversationChannel | undefined) => irPara(() => ({ canal })),
    [irPara],
  )

  const aoSelecionar = useCallback(
    (conversa: string) => irPara(() => ({ conversa }), { manterPagina: true }),
    [irPara],
  )

  const aoTrocarPagina = useCallback(
    (page: number) => irPara(() => ({ page }), { manterPagina: true }),
    [irPara],
  )

  const aoVoltar = useCallback(
    () => irPara(() => ({ conversa: undefined }), { manterPagina: true }),
    [irPara],
  )

  /*
   * Abaixo de 1100px a ficha não cabe ao lado da thread — mas sumir com ela
   * tirava do tablet e do celular atribuir, mover etapa, editar campos e
   * resumir. Ela vira uma gaveta à direita, com trava de foco do Radix.
   */
  const [fichaAberta, setFichaAberta] = useState(false)

  if (accountId === null) {
    return (
      <div className="p-4 sm:p-6">
        <EmptyState
          icon={Building2}
          title={t('pages.conversas.noAccountTitle')}
          description={t('pages.conversas.noAccountBody')}
        />
      </div>
    )
  }

  const temConversaAberta = search.conversa !== undefined

  return (
    <div className="flex h-full min-h-0">
      <ListaConversas
        className={cn(
          'w-full shrink-0 border-r md:w-[320px]',
          temConversaAberta ? 'hidden md:flex' : 'flex',
        )}
        itens={itens}
        total={pagina?.total ?? 0}
        unreadTotal={pagina?.unread_total}
        page={search.page}
        temProxima={pagina?.has_next ?? false}
        carregando={conversasQuery.isPending}
        erro={conversasQuery.isError}
        indisponivel={naoImplementado(conversasQuery.error)}
        onTentarNovamente={() => void conversasQuery.refetch()}
        busca={search.q}
        onBuscar={aoBuscar}
        status={search.status}
        onStatus={aoTrocarStatus}
        periodo={search.periodo}
        onPeriodo={aoTrocarPeriodo}
        responsavel={search.responsavel ?? CARTEIRA_TODOS}
        onResponsavel={aoTrocarResponsavel}
        importados={search.importados}
        onImportados={aoTrocarImportados}
        canal={search.canal}
        onCanal={aoTrocarCanal}
        etapa={search.etapa}
        onEtapa={aoTrocarEtapa}
        etapas={etapas}
        usuarioAtual={dados(permissoesQuery.data)?.user_id}
        membros={membros}
        selecionada={search.conversa}
        onSelecionar={aoSelecionar}
        onPagina={aoTrocarPagina}
      />

      {temConversaAberta && search.conversa ? (
        <ThreadConversa
          className="min-w-0 flex-1"
          accountId={accountId}
          conversaId={search.conversa}
          conversa={conversaAberta}
          onVoltar={aoVoltar}
          onAbrirFicha={() => setFichaAberta(true)}
        />
      ) : (
        <div className="hidden min-w-0 flex-1 items-center justify-center p-6 md:flex">
          <EmptyState
            icon={MessagesSquare}
            title={t('pages.conversas.noSelectionTitle')}
            description={t('pages.conversas.noSelectionBody')}
            className="border-none"
          />
        </div>
      )}

      <FichaLead
        accountId={accountId}
        conversa={conversaAberta}
        onApagada={() =>
          void navigate({
            search: (prev) => ({ ...prev, conversa: undefined }),
            replace: true,
          })
        }
        className="hidden w-[300px] shrink-0 border-l border-border min-[1100px]:flex"
      />

      {/* A MESMA ficha, como gaveta, para as larguras em que ela não cabe. */}
      <DialogPrimitive.Root open={fichaAberta} onOpenChange={setFichaAberta}>
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="fixed inset-0 z-40 bg-scrim data-[state=open]:animate-fade-in min-[1100px]:hidden" />
          <DialogPrimitive.Content
            aria-describedby={undefined}
            className="fixed inset-y-0 right-0 z-50 flex w-full max-w-[340px] flex-col border-l border-border bg-background data-[state=open]:animate-fade-in min-[1100px]:hidden"
          >
            <DialogPrimitive.Title className="sr-only">
              {t('pages.conversas.leadCard')}
            </DialogPrimitive.Title>
            <FichaLead
              accountId={accountId}
              conversa={conversaAberta}
              onApagada={() => {
                setFichaAberta(false)
                void navigate({
                  search: (prev) => ({ ...prev, conversa: undefined }),
                  replace: true,
                })
              }}
              className="min-h-0 flex-1"
            />
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>
    </div>
  )
}
