import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  deleteAccount,
  getListAccountsQueryKey,
} from '@/api/gen/endpoints/accounts/accounts'
import type { Account } from '@/api/gen/model'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'

export interface DialogoApagarContaProps {
  /** Conta em vias de ser apagada. `null` mantém o diálogo fechado. */
  conta: Account | null
  onOpenChange: (aberto: boolean) => void
}

/**
 * Confirmação de exclusão de conta (§2.1).
 *
 * Lacuna 15: o v1 resolvia ações destrutivas com `confirm()` nativo — que não é
 * estilizável, não é acessível e, em duas telas, nem existia. Aqui a barreira é
 * digitar o nome exato: dá para clicar em "Apagar" sem querer, mas não dá para
 * digitar "Clínica Vetor Digital" sem querer.
 *
 * O `confirm` do corpo é o mesmo texto, e o servidor revalida (400 se divergir).
 * A checagem no cliente existe para dar retorno imediato, não para ser a defesa.
 */
export function DialogoApagarConta({
  conta,
  onOpenChange,
}: DialogoApagarContaProps) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const campoId = useId()

  const [digitado, setDigitado] = useState('')

  const apagar = useMutation({
    mutationFn: async (alvo: Account) =>
      deleteAccount(alvo.id, { confirm: alvo.name }),
    onSuccess: async (_resposta, alvo) => {
      await queryClient.invalidateQueries({
        queryKey: getListAccountsQueryKey(),
      })
      toast({
        title: t('pages.contas.deleteSuccess', { name: alvo.name }),
        tone: 'success',
      })
      onOpenChange(false)
    },
    onError: () => {
      toast({
        title: t('pages.contas.deleteErrorTitle'),
        description: t('pages.contas.deleteErrorBody'),
        tone: 'destructive',
      })
    },
  })

  const confere = conta !== null && digitado.trim() === conta.name

  return (
    <Dialog
      open={conta !== null}
      onOpenChange={(aberto) => {
        if (!aberto) setDigitado('')
        onOpenChange(aberto)
      }}
    >
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>
            {t('pages.contas.deleteTitle', { name: conta?.name ?? '' })}
          </DialogTitle>
          <DialogDescription>{t('pages.contas.deleteBody')}</DialogDescription>
        </DialogHeader>

        <form
          className="flex flex-col gap-2"
          onSubmit={(evento) => {
            evento.preventDefault()
            if (conta && confere) apagar.mutate(conta)
          }}
        >
          <Label htmlFor={campoId}>{t('pages.contas.deleteLabel')}</Label>
          <Input
            id={campoId}
            value={digitado}
            autoComplete="off"
            aria-invalid={digitado.length > 0 && !confere}
            aria-describedby={`${campoId}-erro`}
            placeholder={conta?.name ?? ''}
            onChange={(evento) => setDigitado(evento.target.value)}
          />
          <p
            id={`${campoId}-erro`}
            className="min-h-4 text-callout text-destructive"
          >
            {digitado.length > 0 && !confere
              ? t('pages.contas.deleteMismatch')
              : null}
          </p>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => onOpenChange(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              variant="destructive"
              size="sm"
              disabled={!confere || apagar.isPending}
            >
              {apagar.isPending
                ? t('common.loading')
                : t('pages.contas.deleteConfirm')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
