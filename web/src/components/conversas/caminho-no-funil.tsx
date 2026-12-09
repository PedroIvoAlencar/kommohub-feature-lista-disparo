import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useListConversationStageHistory } from '@/api/gen/endpoints/conversations/conversations'
import type { StageMovement } from '@/api/gen/model'
import { tentarSalvoNaoImplementado } from '@/api/erros'
import { dados } from '@/api/unwrap'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatarPrevisao } from '@/lib/date'

/** Quantos movimentos aparecem antes do "ver todos": a ficha é uma coluna estreita. */
const VISIVEIS = 5

/**
 * Por onde o lead passou no funil, do movimento mais novo ao mais antigo, com
 * quem moveu e quando. É o histórico que a Máquina de Vendas mede; aqui ele
 * responde à pergunta de quem abre a conversa: "como ele chegou aqui?".
 */
export function CaminhoNoFunil({ accountId, conversaId }: { accountId: string; conversaId: string }) {
  const { t } = useTranslation()
  const [todos, setTodos] = useState(false)

  const historico = useListConversationStageHistory(accountId, conversaId, {
    query: { retry: tentarSalvoNaoImplementado },
  })
  // Carregando, a seção não aparece: piscar um "nenhum movimento" antes da
  // resposta diria uma coisa falsa.
  if (historico.isPending) return null

  const movimentos = dados(historico.data)?.items ?? []
  const mostrados = todos ? movimentos : movimentos.slice(0, VISIVEIS)

  return (
    <div className="flex flex-col gap-2 border-t border-border p-3">
      <h3 className="text-caption font-medium text-muted-foreground">
        {t('pages.conversas.caminho.titulo')}
      </h3>

      {historico.isError ? (
        <p className="text-caption text-muted-foreground">{t('pages.conversas.caminho.erro')}</p>
      ) : movimentos.length === 0 ? (
        <p className="text-caption text-muted-foreground">{t('pages.conversas.caminho.vazio')}</p>
      ) : (
        <ol className="flex flex-col gap-2.5" aria-label={t('pages.conversas.caminho.titulo')}>
          {mostrados.map((m) => (
            <Movimento key={m.id} movimento={m} />
          ))}
        </ol>
      )}

      {movimentos.length > VISIVEIS ? (
        <Button size="sm" variant="ghost" className="self-start px-1" onClick={() => setTodos((v) => !v)}>
          {todos
            ? t('pages.conversas.caminho.menos')
            : t('pages.conversas.caminho.todos', { count: movimentos.length })}
        </Button>
      ) : null}
    </div>
  )
}

function Movimento({ movimento: m }: { movimento: StageMovement }) {
  const { t } = useTranslation()
  // O funil só aparece quando muda: dentro do mesmo funil ele é ruído.
  const trocouDeFunil = m.from_pipeline !== '' && m.from_pipeline !== m.to_pipeline
  const destino = trocouDeFunil ? `${m.to_pipeline} › ${m.to_stage}` : m.to_stage
  const quando = formatarPrevisao(m.moved_at, {
    hoje: t('pages.conversas.caminho.hoje'),
    amanha: t('pages.conversas.caminho.amanha'),
    ontem: t('pages.conversas.caminho.ontem'),
  })
  // Quem moveu pelo painel tem nome; sem ele (usuário removido), fica "Equipe".
  const autor =
    m.origin === 'painel' && m.user_name ? m.user_name : t(`pages.conversas.caminho.origem.${m.origin}`)

  return (
    <li className="flex flex-col gap-1">
      <div className="flex items-start justify-between gap-2">
        <span className="min-w-0 break-words text-callout font-medium">
          {destino || t('pages.conversas.caminho.semEtapa')}
        </span>
        <Badge tone={m.origin === 'ia' ? 'ai' : 'neutral'} className="shrink-0">
          {autor}
        </Badge>
      </div>
      <span className="text-caption text-muted-foreground">
        {m.from_stage ? `${t('pages.conversas.caminho.de', { etapa: m.from_stage })} · ` : ''}
        {quando ? (
          <time dateTime={m.moved_at}>{t('pages.conversas.caminho.quando', quando)}</time>
        ) : null}
      </span>
    </li>
  )
}
