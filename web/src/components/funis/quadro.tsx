import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { FileSpreadsheet } from 'lucide-react'
import { Link, useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import {
  getListConversationsQueryKey,
  moveConversationStage,
  useListConversations,
} from '@/api/gen/endpoints/conversations/conversations'
import {
  getGetStageLeadCountsQueryKey,
  useGetStageLeadCounts,
  useListStages,
} from '@/api/gen/endpoints/pipelines/pipelines'
import type { Conversation, Stage } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/components/ui/toast'
import { formatarRelativo } from '@/lib/date'
import { cn } from '@/lib/utils'

const CARDS_POR_COLUNA = 15

/**
 * O quadro do CRM: colunas por etapa, cards são as conversas, arrastar move o
 * lead — no modo solo a etapa vive aqui mesmo; com Kommo o card de lá
 * acompanha. O tempo real já invalida a lista de conversas via SSE, então o
 * quadro se atualiza sozinho quando a IA ou outra aba move alguém.
 */
export function QuadroDoFunil({ accountId, pipelineId }: { accountId: string; pipelineId: string }) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()

  const etapasQuery = useListStages(accountId, pipelineId, {
    query: { retry: tentarSalvoNaoImplementado },
  })
  const etapas = dados(etapasQuery.data) ?? []

  const contagensQuery = useGetStageLeadCounts(accountId, pipelineId, {
    query: { retry: tentarSalvoNaoImplementado },
  })
  const contagens = (dados(contagensQuery.data) ?? {}) as Record<string, number>

  // Distância de ativação: sem ela todo clique vira arrasto e ninguém
  // consegue ABRIR uma conversa pelo card. O sensor de teclado move card com
  // espaço + setas — o quadro não pode ser só de mouse.
  const sensores = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor),
  )

  const mover = useMutation({
    mutationFn: ({ conversaId, stageId }: { conversaId: string; stageId: string }) =>
      moveConversationStage(accountId, conversaId, { stage_id: stageId }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
      void queryClient.invalidateQueries({
        queryKey: getGetStageLeadCountsQueryKey(accountId, pipelineId),
      })
    },
    onError: () => toast({ title: t('pages.funis.quadro.moverErro'), tone: 'destructive' }),
  })

  const aoSoltar = (evento: DragEndEvent) => {
    const conversaId = String(evento.active.id)
    const destino = evento.over ? String(evento.over.id) : ''
    const origem = String(evento.active.data.current?.stageId ?? '')
    if (!destino || destino === origem) return
    mover.mutate({ conversaId, stageId: destino })
  }

  if (etapasQuery.isPending) return <Skeleton className="h-64 w-full" />
  if (etapas.length === 0) return null

  return (
    <DndContext sensors={sensores} onDragEnd={aoSoltar}>
      <div className="flex min-h-0 gap-3 overflow-x-auto pb-2">
        {etapas.map((e) => (
          <ColunaDoQuadro
            key={e.id}
            accountId={accountId}
            etapa={e}
            total={contagens[e.id] ?? 0}
            movendo={mover.isPending}
          />
        ))}
      </div>
    </DndContext>
  )
}

function ColunaDoQuadro({
  accountId,
  etapa,
  total,
  movendo,
}: {
  accountId: string
  etapa: Stage
  total: number
  movendo: boolean
}) {
  const { t } = useTranslation()
  const { setNodeRef, isOver } = useDroppable({ id: etapa.id })

  const conversasQuery = useListConversations(
    accountId,
    { stage_id: [etapa.id], per_page: CARDS_POR_COLUNA, sort: 'last_message_desc' },
    { query: { retry: tentarSalvoNaoImplementado } },
  )
  const pagina = dados(conversasQuery.data)
  const conversas = pagina?.items ?? []

  return (
    <section
      ref={setNodeRef}
      aria-label={etapa.name}
      className={cn(
        'flex w-64 shrink-0 flex-col rounded-lg border border-border bg-canvas',
        isOver && 'border-primary bg-primary/5',
      )}
    >
      <header className="flex items-center gap-2 border-b border-border px-3 py-2">
        <span
          aria-hidden
          className="size-2.5 shrink-0 rounded-full"
          style={{ backgroundColor: etapa.color }}
        />
        <h3 className="min-w-0 flex-1 truncate text-callout font-semibold">{etapa.name}</h3>
        <Badge tone="neutral" className="tabular-nums">
          {total}
        </Badge>
      </header>

      <div className={cn('flex min-h-24 flex-1 flex-col gap-2 overflow-y-auto p-2 scrollbar-thin', movendo && 'opacity-70')}>
        {conversasQuery.isPending ? (
          <Skeleton className="h-16 w-full" />
        ) : conversas.length === 0 ? (
          <p className="px-1 py-3 text-center text-caption text-muted-foreground">
            {t('pages.funis.quadro.vazio')}
          </p>
        ) : (
          conversas.map((c) => <CardDoQuadro key={c.id} conversa={c} stageId={etapa.id} />)
        )}
        {pagina?.has_next ? (
          // O excedente não cabe no quadro; o link leva à lista já filtrada
          // por esta etapa, em vez de um texto que aponta para lugar nenhum.
          <Link
            to="/conversas"
            search={{ etapa: etapa.id }}
            className="px-1 pb-1 text-center text-caption font-medium text-foreground underline underline-offset-2 hover:text-primary"
          >
            {t('pages.funis.quadro.maisNaLista', { count: total - conversas.length })}
          </Link>
        ) : null}
      </div>
    </section>
  )
}

function CardDoQuadro({ conversa, stageId }: { conversa: Conversation; stageId: string }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { attributes, listeners, setNodeRef, transform, isDragging } = useDraggable({
    id: conversa.id,
    data: { stageId },
  })

  return (
    <button
      ref={setNodeRef}
      type="button"
      {...attributes}
      {...listeners}
      onClick={() => void navigate({ to: '/conversas', search: { conversa: conversa.id } })}
      style={
        transform
          ? { transform: `translate(${transform.x}px, ${transform.y}px)` }
          : undefined
      }
      className={cn(
        'flex cursor-grab flex-col gap-1 rounded-md border border-border bg-background p-2 text-left shadow-sm',
        'hover:border-primary/50',
        isDragging && 'z-10 cursor-grabbing opacity-90 shadow-lg',
      )}
    >
      <span className="flex items-center justify-between gap-1.5">
        <span className="min-w-0 truncate text-callout font-medium">{conversa.name}</span>
        {conversa.unread > 0 ? (
          <span className="flex shrink-0 items-center gap-1">
            <span aria-hidden className="h-2 w-2 rounded-full bg-primary" />
            <span className="text-caption tabular-nums text-muted-foreground">
              {conversa.unread}
            </span>
          </span>
        ) : null}
      </span>
      {conversa.waiting_first_contact ? (
        <Badge tone="outline" className="w-fit text-caption">
          <FileSpreadsheet className="mr-0.5 size-2.5" />
          {conversa.origin === 'manual'
            ? t('pages.funis.quadro.cadastradoAguardando')
            : t('pages.funis.quadro.importadoAguardando')}
        </Badge>
      ) : (
        <span className="truncate text-caption text-muted-foreground">
          {conversa.last_message_preview ?? conversa.phone}
        </span>
      )}
      {conversa.last_message_at && !conversa.waiting_first_contact ? (
        <span className="text-caption text-muted-foreground">
          {formatarRelativo(conversa.last_message_at)}
        </span>
      ) : null}
    </button>
  )
}
