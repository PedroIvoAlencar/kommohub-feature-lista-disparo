import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, FileSpreadsheet, Sparkles, User } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  getGetConversationQueryKey,
  getListConversationsQueryKey,
  getListConversationStageHistoryQueryKey,
  moveConversationStage,
  putConversationFieldValue,
  useGetConversation,
} from '@/api/gen/endpoints/conversations/conversations'
import { useListAllStages } from '@/api/gen/endpoints/pipelines/pipelines'
import type { LeadCardField } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useToast } from '@/components/ui/toast'

/**
 * O pedaço CRM da ficha: mover o lead de etapa e preencher os campos
 * personalizados — pela EQUIPE, não só pela IA. No modo solo isto é o CRM
 * inteiro; com Kommo, o card de lá acompanha o que se faz aqui.
 */
export function FichaCrm({
  accountId,
  conversaId,
  stageLabel,
}: {
  accountId: string
  conversaId: string
  stageLabel?: string
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()

  const etapasQuery = useListAllStages(accountId, {
    query: { retry: tentarSalvoNaoImplementado },
  })
  const etapas = dados(etapasQuery.data) ?? []

  const detalheQuery = useGetConversation(accountId, conversaId, {
    query: { retry: tentarSalvoNaoImplementado },
  })
  const ficha = dados(detalheQuery.data)?.lead_card?.fields ?? []

  const invalidar = () => {
    void queryClient.invalidateQueries({ queryKey: getGetConversationQueryKey(accountId, conversaId) })
    void queryClient.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
    void queryClient.invalidateQueries({ queryKey: getListConversationStageHistoryQueryKey(accountId, conversaId) })
  }

  const mover = useMutation({
    mutationFn: (stageId: string) => moveConversationStage(accountId, conversaId, { stage_id: stageId }),
    onSuccess: () => {
      invalidar()
      toast({ title: t('pages.conversas.crm.movida'), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.conversas.crm.moverErro'), tone: 'destructive' }),
  })

  const etapaAtual = etapas.find((e) => e.name === stageLabel)

  if (etapas.length === 0 && ficha.length === 0 && !stageLabel) return null

  return (
    <div className="flex flex-col gap-3 border-t border-border p-3">
      <h3 className="text-caption font-medium text-muted-foreground">
        {t('pages.conversas.crm.titulo')}
      </h3>

      {etapas.length === 0 && stageLabel ? (
        // Sem espelho local de etapas (conta Kommo sem sync, ambiente de
        // teste): a etapa aparece como texto, sem seletor.
        <div className="flex flex-col gap-1">
          <span className="text-caption font-medium text-muted-foreground">
            {t('pages.conversas.leadStage')}
          </span>
          <span className="text-callout">{stageLabel}</span>
        </div>
      ) : null}

      {etapas.length > 0 ? (
        <div className="flex flex-col gap-1.5">
          <span className="text-caption font-medium text-muted-foreground">
            {t('pages.conversas.leadStage')}
          </span>
          <Select
            value={etapaAtual?.id ?? ''}
            disabled={mover.isPending}
            onValueChange={(v) => {
              if (v && v !== etapaAtual?.id) mover.mutate(v)
            }}
          >
            <SelectTrigger aria-label={t('pages.conversas.crm.moverPara')}>
              <SelectValue placeholder={t('pages.conversas.crm.semEtapa')} />
            </SelectTrigger>
            <SelectContent>
              {etapas.map((e) => (
                <SelectItem key={e.id} value={e.id}>
                  {e.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      ) : null}

      {ficha.map((campo) => (
        <CampoDaFicha
          key={campo.field_id}
          accountId={accountId}
          conversaId={conversaId}
          campo={campo}
          onSalvo={invalidar}
        />
      ))}
    </div>
  )
}

/**
 * Um campo da ficha, editável inline: mostra o valor com quem preencheu; o
 * salvar só aparece quando o texto muda. select/multiselect ficam como texto
 * livre nesta fase — o backend valida contra as opções e recusa o que não
 * serve, com a mensagem do porquê.
 */
export function CampoDaFicha({
  accountId,
  conversaId,
  campo,
  onSalvo,
}: {
  accountId: string
  conversaId: string
  campo: LeadCardField
  onSalvo: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [texto, setTexto] = useState(campo.value ?? '')

  // O valor do servidor mudou (a IA preencheu no meio do caminho, ou o salvar
  // voltou do servidor): o campo passa a mostrar o valor novo. O ajuste é feito
  // durante a renderização, comparando com o valor anterior, e não num efeito —
  // o efeito pintava o valor velho primeiro e renderizava tudo de novo.
  const [valorAnterior, setValorAnterior] = useState(campo.value)
  if (campo.value !== valorAnterior) {
    setValorAnterior(campo.value)
    setTexto(campo.value ?? '')
  }

  const salvar = useMutation({
    mutationFn: () => putConversationFieldValue(accountId, conversaId, campo.field_id, { value: texto.trim() }),
    onSuccess: () => {
      onSalvo()
      toast({ title: t('pages.conversas.crm.campoSalvo', { nome: campo.name }), tone: 'success' })
    },
    onError: () => toast({ title: t('pages.conversas.crm.campoErro'), tone: 'destructive' }),
  })

  const mudou = texto.trim() !== (campo.value ?? '').trim()

  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-2">
        <span className="text-caption font-medium text-muted-foreground">
          {campo.name}
        </span>
        {campo.filled && campo.filled_by ? (
          <Badge tone={campo.filled_by === 'ai' ? 'ai' : 'neutral'} className="text-caption">
            <IconeDoAutor autor={campo.filled_by} />
            {t(`pages.conversas.crm.autor.${campo.filled_by}`)}
          </Badge>
        ) : null}
      </div>
      <div className="flex items-center gap-1.5">
        <Input
          value={texto}
          onChange={(e) => setTexto(e.target.value)}
          placeholder={t('pages.conversas.crm.vazio')}
          className="h-8 text-callout"
        />
        {mudou ? (
          <Button
            size="sm"
            variant="outline"
            className="h-8 px-2"
            disabled={salvar.isPending}
            onClick={() => salvar.mutate()}
            aria-label={t('common.save')}
          >
            <Check aria-hidden className="size-3.5" />
          </Button>
        ) : null}
      </div>
    </div>
  )
}

/** Quem preencheu, num ícone: IA, planilha de importação ou gente. */
function IconeDoAutor({ autor }: { autor: NonNullable<LeadCardField['filled_by']> }) {
  if (autor === 'ai') return <Sparkles className="mr-0.5 size-2.5" />
  if (autor === 'import') return <FileSpreadsheet className="mr-0.5 size-2.5" />
  return <User className="mr-0.5 size-2.5" />
}
