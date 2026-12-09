import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import { sendMessage } from '@/api/gen/endpoints/conversations/conversations'
import type { Conversation, ConversationThread, ConversationThreadList, MessageThread } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'

import { ComposerDeIntegracao } from './composer-integracao'

vi.mock('@/api/gen/endpoints/conversations/conversations', () => ({
  sendMessage: vi.fn(),
  getListConversationsQueryKey: (a: string) => [`/accounts/${a}/conversations`],
  getListConversationThreadsQueryKey: (a: string, c: string) => [`/accounts/${a}/conversations/${c}/threads`],
  getListMessagesQueryKey: (a: string, c: string) => [`/accounts/${a}/conversations/${c}/messages`],
}))

const enviar = sendMessage as unknown as Mock

const CONVERSA: Conversation = {
  id: 'conv-1',
  name: 'JOAO.COMPRAS',
  phone: '',
  status: 'ai',
  paused: false,
  unread: 0,
  created_at: '2026-10-16T10:00:00Z',
  channel: 'mercadolivre',
  integration_username: 'JOAO.COMPRAS',
}

function pergunta(id: string, titulo: string, extra: Partial<ConversationThread> = {}): ConversationThread {
  return {
    type: 'pergunta',
    id,
    status: 'open',
    awaiting_reply: true,
    public: true,
    single_reply: true,
    max_chars: 2000,
    accepts_media: false,
    created_at: '2026-10-16T13:41:00Z',
    context: { title: titulo },
    ...extra,
  }
}

const trocouDeFio = vi.fn()

/** A thread guarda o fio escolhido; aqui, um estado faz esse papel. */
function ComFio({ fios }: { fios: ConversationThreadList | undefined }) {
  const [escolhido, setEscolhido] = useState<MessageThread | undefined>()
  return (
    <ComposerDeIntegracao
      accountId="conta-1"
      conversaId="conv-1"
      conversa={CONVERSA}
      fios={fios}
      escolhido={escolhido}
      onEscolher={(f) => {
        trocouDeFio(f)
        setEscolhido(f)
      }}
    />
  )
}

function montar(fios: ConversationThreadList | undefined) {
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <ComFio fios={fios} />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  enviar.mockResolvedValue({ status: 201, data: {} })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('a resposta a uma pergunta do Mercado Livre', () => {
  it('avisa que é pública, conta os caracteres e responde a pergunta mais antiga sem assumir a conversa', async () => {
    const usuario = userEvent.setup()
    montar({ items: [pergunta('111', 'Chácara Serra Azul')], next: { type: 'pergunta', id: '111' } })

    expect(screen.getByText('Respondendo à pergunta sobre Chácara Serra Azul')).toBeInTheDocument()
    expect(screen.getByRole('note')).toHaveTextContent('Resposta pública')
    expect(screen.queryByRole('button', { name: /anexar/i })).not.toBeInTheDocument()

    await usuario.type(screen.getByLabelText('Escreva a resposta'), 'Aceitamos, sim!')
    expect(screen.getByText('15 de 2000 caracteres')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Enviar' }))

    await waitFor(() => expect(enviar).toHaveBeenCalledTimes(1))
    const [conta, conversa, corpo] = enviar.mock.calls[0] as [string, string, Record<string, unknown>]
    expect(conta).toBe('conta-1')
    expect(conversa).toBe('conv-1')
    expect(corpo).toMatchObject({ body: 'Aceitamos, sim!', thread: { type: 'pergunta', id: '111' }, takeover: false })
    expect(typeof corpo.idempotency_key).toBe('string')
  })

  it('não deixa enviar acima do limite da plataforma', async () => {
    const usuario = userEvent.setup()
    montar({ items: [pergunta('111', 'Chácara', { max_chars: 10 })], next: { type: 'pergunta', id: '111' } })

    await usuario.type(screen.getByLabelText('Escreva a resposta'), 'Resposta longa demais')
    expect(screen.getByText('21 de 10 caracteres')).toHaveClass('text-destructive')
    expect(screen.getByRole('button', { name: 'Enviar' })).toBeDisabled()
  })

  it('com duas perguntas esperando, dá para escolher qual responder', async () => {
    const usuario = userEvent.setup()
    montar({
      items: [pergunta('111', 'Chácara Serra Azul'), pergunta('112', 'Terreno Centro')],
      next: { type: 'pergunta', id: '111' },
    })

    const escolha = screen.getByLabelText('Pergunta a responder')
    expect(escolha).toHaveValue('pergunta:111')
    await usuario.selectOptions(escolha, 'pergunta:112')
    expect(trocouDeFio).toHaveBeenLastCalledWith({ type: 'pergunta', id: '112' })

    await usuario.type(screen.getByLabelText('Escreva a resposta'), 'Tem escritura.')
    await usuario.click(screen.getByRole('button', { name: 'Enviar' }))
    await waitFor(() => expect(enviar).toHaveBeenCalled())
    expect((enviar.mock.calls[0] as unknown[])[2]).toMatchObject({ thread: { type: 'pergunta', id: '112' } })
  })

  it('no pós-venda a conversa é privada: sem aviso de público, com o aviso do Latin-1, e a resposta assume', async () => {
    const usuario = userEvent.setup()
    const venda: ConversationThread = {
      type: 'pos_venda',
      id: '2000000089077943',
      status: 'open',
      awaiting_reply: true,
      public: false,
      single_reply: false,
      max_chars: 350,
      accepts_media: false,
      latin1_only: true,
      created_at: '2026-10-16T13:41:00Z',
      context: { order_id: '2000000089077943', title: 'Colchão Casal Molas' },
    }
    montar({ items: [venda], next: { type: 'pos_venda', id: '2000000089077943' } })

    expect(screen.getByText('Respondendo ao comprador da venda 2000000089077943 · Colchão Casal Molas')).toBeInTheDocument()
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
    expect(screen.getByText(/não aceita emoji nem aspas curvas/)).toBeInTheDocument()

    await usuario.type(screen.getByLabelText('Escreva a resposta'), 'Chega amanhã!')
    expect(screen.getByText('13 de 350 caracteres')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Enviar' }))
    await waitFor(() => expect(enviar).toHaveBeenCalledTimes(1))
    const corpo = (enviar.mock.calls[0] as unknown[])[2] as Record<string, unknown>
    expect(corpo).toMatchObject({ thread: { type: 'pos_venda', id: '2000000089077943' } })
    // Responder o chat da venda é a equipe atendendo: o padrão do servidor (assumir) vale.
    expect(corpo).not.toHaveProperty('takeover')
  })

  it('sem pergunta esperando, não há o que responder', () => {
    montar({ items: [pergunta('111', 'Chácara', { status: 'answered' })] })
    expect(screen.getByText(/Nenhuma pergunta esperando resposta/)).toBeInTheDocument()
    expect(screen.queryByLabelText('Escreva a resposta')).not.toBeInTheDocument()
  })
})
