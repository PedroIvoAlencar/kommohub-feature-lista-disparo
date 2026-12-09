import { AlertTriangle } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import { SkeletonTable } from '@/components/ui/skeleton'

/**
 * Os três estados de toda consulta, num lugar só: carregando (esqueleto),
 * erro (com "Tentar de novo" — só duas telas tinham) e vazio (com a próxima
 * ação). Cada rota decidia isso por conta própria, e Resumos chegava a
 * mostrar esqueleto para sempre quando a consulta falhava.
 */
export function EstadoDaConsulta({
  carregando,
  erro,
  vazio,
  aoTentarDeNovo,
  esqueleto,
  tituloDoVazio,
  descricaoDoVazio,
  acaoDoVazio,
  children,
}: {
  carregando: boolean
  erro: boolean
  /** A consulta respondeu, mas sem itens. */
  vazio: boolean
  aoTentarDeNovo?: () => void
  /** Placeholder de carregamento; o padrão é uma tabela de 6 linhas. */
  esqueleto?: ReactNode
  tituloDoVazio: string
  descricaoDoVazio?: string
  acaoDoVazio?: ReactNode
  children: ReactNode
}) {
  const { t } = useTranslation()

  if (carregando) {
    return <>{esqueleto ?? <SkeletonTable rows={6} />}</>
  }
  if (erro) {
    return (
      <EmptyState
        icon={AlertTriangle}
        title={t('common.error')}
        description={t('common.errorBody')}
        action={
          aoTentarDeNovo ? (
            <Button variant="outline" size="sm" onClick={aoTentarDeNovo}>
              {t('common.retry')}
            </Button>
          ) : undefined
        }
      />
    )
  }
  if (vazio) {
    return (
      <EmptyState
        title={tituloDoVazio}
        {...(descricaoDoVazio ? { description: descricaoDoVazio } : {})}
        {...(acaoDoVazio ? { action: acaoDoVazio } : {})}
      />
    )
  }
  return <>{children}</>
}
