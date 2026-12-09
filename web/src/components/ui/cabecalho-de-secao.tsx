import type { ReactNode } from 'react'

/**
 * O título de cada cartão de configuração. Configurações, DeepSeek,
 * ElevenLabs, MCP e Números escreviam o próprio `h2` — cada um com um peso —
 * e a mesma tela parecia montada por quatro pessoas.
 */
export function CabecalhoDeSecao({
  titulo,
  descricao,
  children,
}: {
  titulo: string
  /** Uma linha logo abaixo do título, quando o cartão precisa de contexto. */
  descricao?: string
  /** O que fica à direita: selo de estado, botão. */
  children?: ReactNode
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-headline">{titulo}</h2>
        {children}
      </div>
      {descricao ? (
        <p className="text-callout text-muted-foreground">{descricao}</p>
      ) : null}
    </div>
  )
}
