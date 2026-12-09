import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useToast } from '@/components/ui/toast'

/**
 * Um valor em somente-leitura com botão de copiar — a URL de webhook que o
 * cliente cola no Kommo, no uazapi ou na Meta. Selecionar ao focar é para quem
 * prefere o Ctrl+C.
 */
export function CampoCopiavel({
  titulo,
  ajuda,
  valor,
}: {
  titulo: string
  ajuda: string
  valor: string
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [copiado, setCopiado] = useState(false)

  const copiar = async () => {
    try {
      await navigator.clipboard.writeText(valor)
      setCopiado(true)
      window.setTimeout(() => setCopiado(false), 1500)
    } catch {
      toast({ title: t('pages.configuracoes.copyError'), tone: 'destructive' })
    }
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label>{titulo}</Label>
      <div className="flex gap-2">
        <Input
          readOnly
          value={valor}
          onFocus={(e) => e.currentTarget.select()}
          className="font-mono text-callout"
          aria-label={titulo}
        />
        <Button
          type="button"
          variant="outline"
          onClick={copiar}
          className="shrink-0"
        >
          {copiado
            ? t('pages.configuracoes.copied')
            : t('pages.configuracoes.copy')}
        </Button>
      </div>
      <p className="text-callout text-muted-foreground">{ajuda}</p>
    </div>
  )
}
