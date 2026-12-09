import { useTranslation } from 'react-i18next'

import type { SyncState } from '@/api/gen/model'
import { Badge } from '@/components/ui/badge'

/**
 * Selo do estado de sincronização de um item do catálogo. `synced` = igual ao
 * Kommo; `pending` = editado aqui, aguardando empurrar; `local` = criado aqui e
 * ainda inexistente no Kommo. Um lugar só para não divergir entre telas.
 */
export function SyncBadge({ state }: { state: SyncState }) {
  const { t } = useTranslation()
  const tone = state === 'synced' ? 'success' : state === 'pending' ? 'warning' : 'neutral'
  return <Badge tone={tone}>{t(`syncState.${state}`)}</Badge>
}
