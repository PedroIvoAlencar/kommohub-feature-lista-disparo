import { useTranslation } from 'react-i18next'

import type { Conversation } from '@/api/gen/model'
import { estadoDaJanela } from '@/lib/canal'
import { formatarPrevisao } from '@/lib/date'

/**
 * O selo de quem escreveu fora do WhatsApp (Instagram, Mercado Livre). O
 * WhatsApp é o canal de sempre e não ganha selo: marcar toda linha seria ruído.
 */
export function SeloDoCanal({ conversa }: { conversa: Pick<Conversation, 'channel'> }) {
  const { t } = useTranslation()
  if (!conversa.channel || conversa.channel === 'whatsapp') return null
  return (
    <span className="shrink-0 rounded border border-border px-1 text-caption text-muted-foreground">
      {t(`pages.conversas.canal.${conversa.channel}`)}
    </span>
  )
}

/**
 * Até quando dá para responder no Instagram, onde a Meta limita a resposta.
 * Fica junto da caixa de envio, que é onde a regra pesa.
 */
export function IndicadorDeJanela({
  conversa,
}: {
  conversa: Pick<Conversation, 'channel' | 'phone' | 'instagram_username' | 'reply_window'>
}) {
  const { t } = useTranslation()
  const estado = estadoDaJanela(conversa)
  if (estado.tipo === 'livre') return null
  const quando = (iso: string) => {
    const p = formatarPrevisao(iso, { hoje: t('pages.ritmo.hoje'), amanha: t('pages.ritmo.amanha'), ontem: t('pages.ritmo.ontem') })
    return p ? t('pages.ritmo.quando', p) : ''
  }
  const texto =
    estado.tipo === 'aberta'
      ? t('pages.conversas.janela.aberta', { quando: quando(estado.ate) })
      : estado.tipo === 'soEquipe'
        ? t('pages.conversas.janela.soEquipe', { quando: quando(estado.ate) })
        : t('pages.conversas.janela.fechada')
  return <p className="mb-2 text-caption text-muted-foreground">{texto}</p>
}
