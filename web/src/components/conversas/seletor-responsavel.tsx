import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import {
  getListConversationsQueryKey,
  setConversationAssignee,
} from '@/api/gen/endpoints/conversations/conversations'
import { useListAssignees } from '@/api/gen/endpoints/conversations/conversations'
import { dados } from '@/api/unwrap'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useToast } from '@/components/ui/toast'

/** O Radix não aceita value="", então a opção "sem responsável" tem sentinela. */
const NINGUEM = '__ninguem__'

export interface SeletorResponsavelProps {
  accountId: string
  conversaId: string
  assigneeUserId?: string | null
}

/**
 * Quem responde por este lead — o dono da oportunidade, não quem está
 * digitando agora (isso é o handoff, que a barra de status mostra).
 *
 * A lista vem de /assignees: admin e operator da conta, com a carga de cada um
 * do lado. A carga aparece no seletor de propósito — atribuir às cegas é como
 * o time acaba com uma pessoa segurando trinta leads e outra com três.
 */
export function SeletorResponsavel({
  accountId,
  conversaId,
  assigneeUserId,
}: SeletorResponsavelProps) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const qc = useQueryClient()

  const elegiveis = useListAssignees(accountId, {
    query: { enabled: Boolean(accountId), retry: tentarSalvoNaoImplementado },
  })
  const pessoas = dados(elegiveis.data)?.items ?? []

  const atribuir = useMutation({
    mutationFn: (userId: string | null) =>
      setConversationAssignee(accountId, conversaId, { assignee_user_id: userId }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: getListConversationsQueryKey(accountId) })
      toast({ title: t('pages.conversas.assigneeSaved'), tone: 'success' })
    },
    onError: () => toast({ title: t('common.error'), tone: 'destructive' }),
  })

  // Conta sem ninguém elegível (ou servidor antigo, sem a rota): dizer o porquê
  // vale mais que um seletor vazio que não faz nada.
  if (!pessoas.length) {
    return <p className="text-caption text-muted-foreground">{t('pages.conversas.noAssignees')}</p>
  }

  return (
    <Select
      value={assigneeUserId ?? NINGUEM}
      onValueChange={(v) => atribuir.mutate(v === NINGUEM ? null : v)}
      disabled={atribuir.isPending}
    >
      <SelectTrigger className="h-8 text-callout">
        <SelectValue placeholder={t('pages.conversas.noAssignee')} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={NINGUEM}>{t('pages.conversas.noAssignee')}</SelectItem>
        {pessoas.map((p) => (
          <SelectItem key={p.user_id} value={p.user_id}>
            {p.name} · {t('pages.conversas.openLeads', { count: p.open_leads })}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
