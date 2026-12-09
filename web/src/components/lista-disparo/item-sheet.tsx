import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import type { ListaDeDisparoItem } from '@/api/gen/model'
import { useAtualizarListaDeDisparo } from './use-lista-disparo'

export function ItemSheet({ item, accountId, open, onOpenChange }: {
  item: ListaDeDisparoItem | null
  accountId: string | null
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const [obs, setObs] = useState('')
  const { mutate, isPending } = useAtualizarListaDeDisparo(accountId)

  useEffect(() => {
    if (item) setObs(item.observacao)
  }, [item])

  if (!item) return null

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{item.nome || item.numero}</DialogTitle>
          <DialogDescription>
            {item.instagram || t('pages.listaDisparo.semInstagram', 'Sem Instagram')}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4 py-4">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="numero">{t('pages.listaDisparo.colNumero', 'Número')}</Label>
            <Input id="numero" value={item.numero} disabled />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="obs">{t('pages.listaDisparo.observacao', 'Observação')}</Label>
            <Textarea
              id="obs"
              rows={6}
              value={obs}
              onChange={(e) => setObs(e.target.value)}
              placeholder={t('pages.listaDisparo.obsPlaceholder', 'Anotações sobre essa loja...')}
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={isPending}>
            {t('common.cancel', 'Cancelar')}
          </Button>
          <Button
            onClick={() => mutate({ id: item.id, body: { observacao: obs } }, { onSuccess: () => onOpenChange(false) })}
            disabled={isPending}
          >
            {isPending ? t('common.saving', 'Salvando...') : t('common.save', 'Salvar')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}