import { Archive, Pause, Sparkles, UserRound, Users } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { ConversationStatus } from '@/api/gen/model'
import { cn } from '@/lib/utils'

/**
 * A assinatura visual do painel: quem conduz a conversa.
 *
 * O produto existe para a passagem de bastão entre a IA e as pessoas, e é
 * isso que a equipe procura na lista. Então a cor significa só isso — IA
 * violeta, equipe azul, aguardando âmbar — e aparece como um trilho de 3px
 * na borda da linha e do cabeçalho, sempre acompanhado do rótulo em texto:
 * cor nunca é o único canal.
 */

interface Conducao {
  icone: LucideIcon
  /** Chave do rótulo; `human` usa o nome do responsável quando existe. */
  chave:
    | 'pages.conversas.conducaoIa'
    | 'pages.conversas.conducaoEquipe'
    | 'pages.conversas.conducaoAguardando'
    | 'pages.conversas.conducaoPausada'
    | 'pages.conversas.conducaoEncerrada'
  /** Classe do trilho; null = sem trilho (encerrada). */
  trilho: string | null
  texto: string
}

const CONDUCAO: Record<ConversationStatus, Conducao> = {
  ai: {
    icone: Sparkles,
    chave: 'pages.conversas.conducaoIa',
    trilho: 'bg-ai',
    texto: 'text-ai',
  },
  human: {
    icone: UserRound,
    chave: 'pages.conversas.conducaoEquipe',
    trilho: 'bg-equipe',
    texto: 'text-equipe',
  },
  handoff: {
    icone: Users,
    chave: 'pages.conversas.conducaoAguardando',
    trilho: 'bg-warning',
    texto: 'text-warning',
  },
  paused: {
    icone: Pause,
    chave: 'pages.conversas.conducaoPausada',
    trilho: 'trilho-tracejado',
    texto: 'text-muted-foreground',
  },
  closed: {
    icone: Archive,
    chave: 'pages.conversas.conducaoEncerrada',
    trilho: null,
    texto: 'text-muted-foreground',
  },
}

function conducaoDe(status: ConversationStatus): Conducao {
  // Um status fora do enum não pode virar tela branca: cai no neutro.
  return CONDUCAO[status] ?? CONDUCAO.closed
}

/**
 * O trilho vertical. O pai precisa de `relative`; a troca de condução anima
 * a cor em 200ms (instantânea com movimento reduzido, via regra global).
 */
export function TrilhoDeConducao({
  status,
  className,
}: {
  status: ConversationStatus
  className?: string
}) {
  const { trilho } = conducaoDe(status)
  if (!trilho) return null
  if (trilho === 'trilho-tracejado') {
    return (
      <span
        aria-hidden
        className={cn(
          'absolute bottom-1 left-0 top-1 border-l-[3px] border-dashed border-input',
          className,
        )}
      />
    )
  }
  return (
    <span
      aria-hidden
      className={cn(
        'absolute bottom-1 left-0 top-1 w-[3px] rounded-full transition-colors duration-200',
        trilho,
        className,
      )}
    />
  )
}

/**
 * O rótulo que acompanha o trilho: ícone + texto na cor da condução.
 * Em `human`, o nome de quem assumiu vale mais do que a palavra "Equipe".
 */
export function RotuloDeConducao({
  status,
  nomeDoResponsavel,
  longo = false,
  className,
}: {
  status: ConversationStatus
  nomeDoResponsavel?: string | undefined
  /** Frase inteira para o cabeçalho: "Conduzida pela IA", "Com Ana". */
  longo?: boolean
  className?: string
}) {
  const { t } = useTranslation()
  const conducao = conducaoDe(status)
  const Icone = conducao.icone
  let rotulo: string
  if (status === 'human' && nomeDoResponsavel) {
    rotulo = longo
      ? t('pages.conversas.conducaoCom', { name: nomeDoResponsavel })
      : nomeDoResponsavel
  } else if (status === 'ai' && longo) {
    rotulo = t('pages.conversas.conducaoPelaIa')
  } else {
    rotulo = t(conducao.chave)
  }

  return (
    <span
      className={cn(
        'inline-flex min-w-0 items-center gap-1 text-caption font-medium transition-colors duration-200',
        conducao.texto,
        className,
      )}
    >
      <Icone aria-hidden className="h-3 w-3 shrink-0" />
      <span className="truncate">{rotulo}</span>
    </span>
  )
}

/** O ponto colorido das opções de filtro — o mesmo código de cor do trilho. */
export function PontoDeConducao({
  status,
  className,
}: {
  status: ConversationStatus
  className?: string
}) {
  const { trilho } = conducaoDe(status)
  return (
    <span
      aria-hidden
      className={cn(
        'h-2 w-2 shrink-0 rounded-full',
        trilho === 'trilho-tracejado' || !trilho ? 'bg-input' : trilho,
        className,
      )}
    />
  )
}
