import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

/**
 * A marca num lugar só. O login mostrava um "K" cravado — resquício do nome
 * KommoHub — enquanto o resto do produto derivava "Z" de `common.appName`.
 * O índigo vive aqui (e no favicon); os controles do painel são de tinta.
 */
export function BrandMark({
  comNome = false,
  className,
}: {
  comNome?: boolean
  className?: string
}) {
  const { t } = useTranslation()
  const nome = t('common.appName')

  return (
    <span className={cn('flex items-center gap-2.5', className)}>
      <span
        aria-hidden={comNome}
        className="flex h-9 w-9 items-center justify-center rounded-xl bg-brand text-base font-extrabold text-brand-foreground"
      >
        {nome.charAt(0)}
      </span>
      {comNome ? (
        <span className="text-headline font-bold tracking-tight">{nome}</span>
      ) : (
        <span className="sr-only">{nome}</span>
      )}
    </span>
  )
}
