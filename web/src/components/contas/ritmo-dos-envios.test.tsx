import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import {
  resumeOutboundPacing,
  updateOutboundPacing,
  useListOutboundPacing,
  useListOutboundQueue,
} from '@/api/gen/endpoints/whatsapp/whatsapp'
import type { NumberPacing, OutboundItem } from '@/api/gen/model'
import { ApiError } from '@/api/http'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { formatarPrevisao } from '@/lib/date'
import { usePodeAjustarEnvios } from '@/lib/permissoes'
import { queryClient } from '@/lib/queryClient'

import { SecaoRitmoDosEnvios } from './ritmo-dos-envios'

vi.mock('@/api/gen/endpoints/whatsapp/whatsapp', () => ({
  useListOutboundPacing: vi.fn(),
  useListOutboundQueue: vi.fn(),
  updateOutboundPacing: vi.fn(),
  resumeOutboundPacing: vi.fn(),
  getListOutboundPacingQueryKey: (a: string) => [`/accounts/${a}/outbound-pacing`],
  getListOutboundQueueQueryKey: (a: string) => [`/accounts/${a}/outbound-queue`],
}))
vi.mock('@/lib/permissoes', () => ({ usePodeAjustarEnvios: vi.fn() }))
// O link da conversa é do roteador; aqui basta o texto e o destino.
vi.mock('@tanstack/react-router', () => ({
  Link: ({ children, search }: { children: ReactNode; search: { conversa: string } }) => (
    <a href={`/conversas?conversa=${search.conversa}`}>{children}</a>
  ),
}))

const listaRitmo = useListOutboundPacing as unknown as Mock
const listaFila = useListOutboundQueue as unknown as Mock
const gravar = updateOutboundPacing as unknown as Mock
const retomar = resumeOutboundPacing as unknown as Mock
const podeAjustar = usePodeAjustarEnvios as unknown as Mock

const PADRAO = {
  interval_min_seconds: 60,
  interval_max_seconds: 180,
  max_per_hour: 30,
  max_per_day: 200,
  window_start_minute: 480,
  window_end_minute: 1200,
  weekdays: [1, 2, 3, 4, 5, 6],
}

function numero(n: Partial<NumberPacing>): NumberPacing {
  return {
    lane: 'principal',
    name: 'Número principal',
    settings: PADRAO,
    status: 'idle',
    queued: 0,
    sent_last_hour: 0,
    sent_last_day: 0,
    ...n,
  }
}

const daqui = (minutos: number) => new Date(Date.now() + minutos * 60_000).toISOString()
// "hoje às 14:32" — ou "amanhã às 00:05" se a suíte rodar perto da meia-noite.
// O formatador tem o teste dele (date.test.ts); aqui vale a frase montada.
const previsto = (minutos: number) => formatarPrevisao(daqui(minutos), { hoje: 'hoje', amanha: 'amanhã', ontem: 'ontem' })!
const quando = (minutos: number) => `${previsto(minutos).dia} às ${previsto(minutos).hora}`

function montar(numeros: NumberPacing[], fila: OutboundItem[] = []) {
  listaRitmo.mockReturnValue({ data: { data: numeros, status: 200 }, isLoading: false })
  listaFila.mockReturnValue({
    data: { data: { items: fila, total: fila.length, page: 1, per_page: 20, has_next: false }, status: 200 },
    isLoading: false,
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <SecaoRitmoDosEnvios accountId="conta-1" />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  podeAjustar.mockReturnValue(true)
  gravar.mockResolvedValue({ data: numero({}), status: 200 })
  retomar.mockResolvedValue({ data: numero({}), status: 200 })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('ritmo dos envios automáticos', () => {
  it('diz o que cada número espera, e o aviso de que espaçar não torna permitido', () => {
    montar([
      numero({ lane: 'a', name: 'Loja', status: 'scheduled', wait_reason: 'window', queued: 4, next_send_at: daqui(5) }),
      numero({ lane: 'b', name: 'Vendas', status: 'scheduled', wait_reason: 'number_disconnected', queued: 1 }),
      numero({ lane: 'c', name: 'Suporte', status: 'sending', queued: 2, sent_last_hour: 3, sent_last_day: 41 }),
    ])

    expect(screen.getByText(/envio automático em massa pelo WhatsApp comum é contra os termos/)).toBeInTheDocument()
    expect(
      screen.getByText(`4 mensagens na fila, esperando a janela de horário: abre ${quando(5)}.`),
    ).toBeInTheDocument()
    expect(screen.getByText('1 mensagem na fila, esperando o número reconectar.')).toBeInTheDocument()
    expect(screen.getByText('2 mensagens na fila; a próxima sai agora.')).toBeInTheDocument()
    expect(screen.getByText('3 enviadas na última hora · 41 nas últimas 24 horas')).toBeInTheDocument()
    expect(
      screen.getAllByText('Um envio a cada 60 a 180 s · até 30 por hora e 200 por dia · puxa conversa das 08:00 às 20:00, seg, ter, qua, qui, sex, sáb'),
    ).toHaveLength(3)
  })

  it('número pausado diz por quê e até quando, e retomar chama o servidor', async () => {
    const usuario = userEvent.setup()
    montar([
      numero({ status: 'paused', pause_reason: '3 falhas seguidas no envio', paused_until: daqui(20), queued: 2 }),
      numero({
        lane: 'loja',
        name: 'Loja',
        status: 'paused',
        pause_reason: '3 leads pediram para parar depois de receber mensagem automática',
      }),
    ])

    expect(
      screen.getByText(
        `Motivo da pausa: 3 falhas seguidas no envio. Volta sozinho ${quando(20)}, ou retome agora.`,
      ),
    ).toBeInTheDocument()
    expect(screen.getByText(/pediram para parar depois de receber mensagem automática\. Só volta quando alguém retomar\./)).toBeInTheDocument()

    const [, daLoja] = screen.getAllByRole('button', { name: 'Retomar envios' })
    await usuario.click(daLoja!)
    await waitFor(() => expect(retomar).toHaveBeenCalledWith('conta-1', 'loja'))
  })

  it('ajustar manda o ritmo inteiro, com o fim 00:00 como meia-noite, e mostra a recusa do servidor', async () => {
    const usuario = userEvent.setup()
    gravar.mockRejectedValueOnce(
      new ApiError(422, { code: 'ritmo_invalido', error: 'O teto por hora não pode passar do teto por dia.' }),
    )
    montar([numero({})])

    await usuario.click(screen.getByRole('button', { name: 'Ajustar ritmo' }))
    const minimo = screen.getByRole('spinbutton', { name: 'Intervalo mínimo, em segundos' })
    await usuario.clear(minimo)
    await usuario.type(minimo, '30')
    await usuario.click(screen.getByRole('button', { name: 'domingo' }))
    await usuario.click(screen.getByRole('button', { name: 'sábado' }))
    const fim = screen.getByLabelText('Fim da janela')
    await usuario.clear(fim)
    await usuario.type(fim, '00:00')
    await usuario.click(screen.getByRole('button', { name: 'Salvar ritmo' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('O teto por hora não pode passar do teto por dia.')
    expect(gravar).toHaveBeenCalledWith('conta-1', 'principal', {
      ...PADRAO,
      interval_min_seconds: 30,
      window_end_minute: 1440,
      weekdays: [0, 1, 2, 3, 4, 5],
    })
  })

  it('quem só lê vê o ritmo, sem retomar nem salvar', async () => {
    const usuario = userEvent.setup()
    podeAjustar.mockReturnValue(false)
    montar([numero({ status: 'paused', pause_reason: '3 falhas seguidas no envio', paused_until: daqui(20) })])

    expect(screen.queryByRole('button', { name: 'Retomar envios' })).not.toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Ver ritmo' }))
    expect(screen.getByRole('spinbutton', { name: 'Intervalo mínimo, em segundos' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Salvar ritmo' })).not.toBeInTheDocument()
  })

  it('a fila mostra quando cada um sai, e o recorte vai para o servidor', async () => {
    const usuario = userEvent.setup()
    montar(
      [numero({ status: 'sending', queued: 1 })],
      [
        {
          id: 'e1',
          lane: 'principal',
          conversation_id: 'conv-1',
          conversation_name: 'Ana Souza',
          origin: 'cadence',
          kind: 'proactive',
          text: 'Oi, Ana! Ainda tem interesse?',
          status: 'queued',
          created_at: daqui(-1),
          estimated_at: daqui(3),
        },
      ],
    )

    const item = screen.getByRole('listitem')
    expect(within(item).getByRole('link', { name: 'Ana Souza' })).toHaveAttribute('href', '/conversas?conversa=conv-1')
    expect(within(item).getByText(`sai ${previsto(3).dia}, por volta das ${previsto(3).hora}`)).toBeInTheDocument()
    expect(within(item).getByText('Puxa conversa · Cadência')).toBeInTheDocument()
    expect(listaFila).toHaveBeenLastCalledWith(
      'conta-1',
      { status: ['queued', 'sending'], page: 1, per_page: 20 },
      expect.anything(),
    )

    await usuario.click(screen.getByRole('radio', { name: 'Com problema' }))
    expect(listaFila).toHaveBeenLastCalledWith(
      'conta-1',
      { status: ['failed', 'uncertain'], page: 1, per_page: 20 },
      expect.anything(),
    )
  })
})
