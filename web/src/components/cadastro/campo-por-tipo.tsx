import { useTranslation } from 'react-i18next'

import type { CustomField } from '@/api/gen/model'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

/** Sentinela do Select para "sem valor" — o Radix não aceita valor vazio. */
const VAZIO = '__vazio__'

/**
 * Um campo da ficha no formulário de cadastro, no controle que o tipo pede. O
 * valor viaja como texto: o servidor valida e normaliza (data dd/mm/aaaa,
 * número com vírgula, opção pelo nome), igual à planilha e à ficha.
 */
export function CampoPorTipo({
  campo,
  valor,
  erro,
  onChange,
}: {
  campo: CustomField
  valor: string
  erro?: string
  onChange: (valor: string) => void
}) {
  const { t } = useTranslation()
  const id = `campo-${campo.id}`
  const opcoes = campo.options ?? []

  let controle
  switch (campo.field_type) {
    case 'select':
      controle = (
        <Select value={valor === '' ? VAZIO : valor} onValueChange={(v) => onChange(v === VAZIO ? '' : v)}>
          <SelectTrigger id={id} aria-invalid={erro ? true : undefined}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={VAZIO}>{t('pages.cadastro.semValor')}</SelectItem>
            {opcoes.map((o) => (
              <SelectItem key={o.id} value={o.value}>
                {o.value}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
      break
    case 'multiselect': {
      const marcadas = new Set(
        valor
          .split(',')
          .map((v) => v.trim())
          .filter(Boolean),
      )
      controle = (
        <div id={id} role="group" aria-labelledby={`${id}-rotulo`} className="flex flex-wrap gap-1.5">
          {opcoes.map((o) => {
            const ligada = marcadas.has(o.value)
            return (
              <button
                key={o.id}
                type="button"
                aria-pressed={ligada}
                onClick={() => {
                  const proximas = new Set(marcadas)
                  if (ligada) proximas.delete(o.value)
                  else proximas.add(o.value)
                  onChange(opcoes.filter((x) => proximas.has(x.value)).map((x) => x.value).join(', '))
                }}
                className={cn(
                  'rounded-full border px-2.5 py-1 text-callout transition-colors',
                  ligada ? 'border-foreground bg-foreground text-background' : 'border-border hover:bg-muted',
                )}
              >
                {o.value}
              </button>
            )
          })}
        </div>
      )
      break
    }
    default:
      controle = (
        <Input
          id={id}
          value={valor}
          inputMode={campo.field_type === 'number' ? 'decimal' : undefined}
          placeholder={
            campo.field_type === 'date'
              ? 'dd/mm/aaaa'
              : campo.field_type === 'datetime'
                ? 'dd/mm/aaaa hh:mm'
                : undefined
          }
          aria-invalid={erro ? true : undefined}
          onChange={(e) => onChange(e.target.value)}
        />
      )
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label id={`${id}-rotulo`} htmlFor={campo.field_type === 'multiselect' ? undefined : id}>
        {campo.name}
      </Label>
      {controle}
      {erro ? (
        <p role="alert" className="text-caption text-destructive">
          {erro}
        </p>
      ) : null}
    </div>
  )
}
