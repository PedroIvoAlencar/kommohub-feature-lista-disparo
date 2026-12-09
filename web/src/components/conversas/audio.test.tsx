import { render, screen } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'

import type { Message } from '@/api/gen/model'
import i18n from '@/i18n'

import { CorpoMensagem } from './thread-conversa'

function mensagemDeAudio(extra: Partial<Message>): Message {
  return {
    id: '11111111-1111-1111-1111-111111111111',
    conversation_id: '22222222-2222-2222-2222-222222222222',
    author: 'lead',
    type: 'audio',
    created_at: '2026-09-14T12:00:00Z',
    ...extra,
  }
}

function montar(m: Message) {
  const { container } = render(
    <I18nextProvider i18n={i18n}>
      <CorpoMensagem mensagem={m} />
    </I18nextProvider>,
  )
  return container
}

describe('nota de voz na thread', () => {
  // O player só existe quando o servidor assinou a URL. Durante muito tempo
  // media_url nunca foi preenchido e esta bolha era só um rótulo "Áudio".
  it('toca o áudio quando a URL assinada chega', () => {
    const container = montar(
      mensagemDeAudio({ media_url: 'https://bucket.exemplo/audios/x/y.ogg?assinatura=1' }),
    )
    const player = container.querySelector('audio')
    expect(player).not.toBeNull()
    expect(player?.getAttribute('src')).toContain('audios/x/y.ogg')
  })

  // Lacuna 9: a v1 escrevia "0:19" embaixo de todo áudio, inclusive os de dois
  // segundos. Duração ausente agora não vira número nenhum.
  it('mostra a duração real e omite o que não sabe', () => {
    expect(montar(mensagemDeAudio({ media_duration_seconds: 75 })).textContent).toContain('1:15')
    expect(montar(mensagemDeAudio({})).textContent).not.toMatch(/\d:\d\d/)
  })

  // Sem bucket configurado (ou com ele fora do ar) a transcrição é o que resta
  // para ler — some o player, não a mensagem.
  it('mantém a transcrição quando não há player', () => {
    const container = montar(mensagemDeAudio({ transcription: 'bom dia, quero um orçamento' }))
    expect(container.querySelector('audio')).toBeNull()
    expect(screen.getByText('bom dia, quero um orçamento')).toBeTruthy()
  })
})
