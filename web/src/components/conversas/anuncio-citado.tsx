import { useTranslation } from 'react-i18next'

import type { MessageContext } from '@/api/gen/model'

/** O preço como o comprador vê no anúncio. */
function formatarPrecoDoAnuncio(preco: number, moeda: string | undefined): string {
  try {
    return new Intl.NumberFormat('pt-BR', { style: 'currency', currency: moeda || 'BRL' }).format(preco)
  } catch {
    return preco.toLocaleString('pt-BR')
  }
}

/**
 * O anúncio que a pergunta cita, como estava quando ela chegou: quem responde
 * precisa ver de que produto se trata sem sair do painel.
 */
export function AnuncioCitado({ contexto }: { contexto: MessageContext }) {
  const { t } = useTranslation()
  if (!contexto.title && !contexto.link) return null
  return (
    <span className="flex items-center gap-2 rounded-md border border-border bg-background/70 p-2">
      {contexto.thumbnail ? (
        <img src={contexto.thumbnail} alt="" loading="lazy" className="size-10 shrink-0 rounded object-cover" />
      ) : null}
      <span className="flex min-w-0 flex-col">
        {contexto.title ? <span className="truncate text-caption font-medium">{contexto.title}</span> : null}
        <span className="flex flex-wrap gap-x-2 text-caption text-muted-foreground">
          {contexto.price !== undefined ? <span>{formatarPrecoDoAnuncio(contexto.price, contexto.currency)}</span> : null}
          {contexto.stock !== undefined ? <span>{t('pages.conversas.pergunta.estoque', { count: contexto.stock })}</span> : null}
          {contexto.link ? (
            <a href={contexto.link} target="_blank" rel="noreferrer" className="text-primary underline underline-offset-2">
              {t('pages.conversas.pergunta.verAnuncio')}
            </a>
          ) : null}
        </span>
      </span>
    </span>
  )
}
