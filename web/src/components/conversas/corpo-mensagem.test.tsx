import { render, screen } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'

import type { Message } from '@/api/gen/model'
import i18n from '@/i18n'

import { CorpoMensagem } from './thread-conversa'

function mostrar(m: Partial<Message>) {
  render(
    <I18nextProvider i18n={i18n}>
      <CorpoMensagem mensagem={{ id: 'm1', conversation_id: 'c1', author: 'lead', type: 'text', body: '', created_at: '2026-09-29T10:00:00Z', ...m }} />
    </I18nextProvider>,
  )
}

describe('a bolha da mensagem do Instagram', () => {
  it('comentário num post diz que é comentário e leva à publicação', () => {
    mostrar({ type: 'comment', body: 'qual o preço?', media_url: 'https://www.instagram.com/reel/ABC/' })
    expect(screen.getByText('Comentou num post')).toBeInTheDocument()
    expect(screen.getByText('qual o preço?')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Ver a publicação' })).toHaveAttribute('href', 'https://www.instagram.com/reel/ABC/')
  })

  it('vídeo do Direct aparece como vídeo, não como texto vazio', () => {
    const { container } = render(
      <I18nextProvider i18n={i18n}>
        <CorpoMensagem mensagem={{ id: 'm2', conversation_id: 'c1', author: 'lead', type: 'video', body: 'olha', media_url: 'https://cdn.teste/v.mp4', created_at: '2026-09-29T10:00:00Z' }} />
      </I18nextProvider>,
    )
    expect(container.querySelector('video')).toHaveAttribute('src', 'https://cdn.teste/v.mp4')
    expect(screen.getByText('olha')).toBeInTheDocument()
  })
})

describe('a bolha do documento', () => {
  it('mostra o nome do arquivo como link, e a legenda embaixo', () => {
    render(
      <I18nextProvider i18n={i18n}>
        <CorpoMensagem
          mensagem={{
            id: 'd1', conversation_id: 'c', author: 'human', type: 'document', created_at: new Date().toISOString(),
            body: 'Segue a proposta', media_name: 'Proposta Março.pdf', media_url: 'https://bucket.teste/anexos/x.pdf?assinatura=1',
          }}
        />
      </I18nextProvider>,
    )
    expect(screen.getByRole('link', { name: 'Proposta Março.pdf' })).toHaveAttribute('href', 'https://bucket.teste/anexos/x.pdf?assinatura=1')
    expect(screen.getByText('Segue a proposta')).toBeInTheDocument()
  })

  it('sem nome (mensagem antiga), o corpo é o rótulo', () => {
    render(
      <I18nextProvider i18n={i18n}>
        <CorpoMensagem
          mensagem={{
            id: 'd2', conversation_id: 'c', author: 'lead', type: 'document', created_at: new Date().toISOString(),
            body: 'tabela.pdf', media_url: 'https://bucket.teste/x.pdf',
          }}
        />
      </I18nextProvider>,
    )
    expect(screen.getByRole('link', { name: 'tabela.pdf' })).toBeInTheDocument()
  })
})

describe('a bolha da pergunta no anúncio', () => {
  it('diz que é pergunta e mostra o anúncio com o preço e o link', () => {
    mostrar({
      type: 'question',
      body: 'Aceita financiamento pela Caixa?',
      thread: { type: 'pergunta', id: '111' },
      context: {
        title: 'Chácara 1.850 m² · Serra Azul',
        price: 79900,
        currency: 'BRL',
        stock: 1,
        link: 'https://produto.mercadolivre.com.br/MLB-4012345678',
      },
    })
    expect(screen.getByText('Pergunta no anúncio')).toBeInTheDocument()
    expect(screen.getByText('Chácara 1.850 m² · Serra Azul')).toBeInTheDocument()
    expect(screen.getByText(/79\.900,00/)).toBeInTheDocument()
    expect(screen.getByText('1 em estoque')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Ver anúncio' })).toHaveAttribute('href', 'https://produto.mercadolivre.com.br/MLB-4012345678')
    expect(screen.getByText('Aceita financiamento pela Caixa?')).toBeInTheDocument()
  })
})
