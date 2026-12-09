import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'

import { ApiError } from '@/api/http'
import {
  setSalesMachineStageMap,
  useGetSalesMachineConfig,
  useGetSalesMachineMetrics,
} from '@/api/gen/endpoints/sales-machine/sales-machine'
import type { SalesMachineConfig, SalesMachineMetrics } from '@/api/gen/model'
import { ToastProvider } from '@/components/ui/toast'
import i18n from '@/i18n'
import { queryClient } from '@/lib/queryClient'
import { useContaAtual } from '@/lib/use-conta-atual'
import type { AbaDaIntegracao, FiltrosDoPainel } from '@/routes/search'

import { SecaoMaquinaDeVendas } from './maquina-de-vendas'

vi.mock('@/api/gen/endpoints/sales-machine/sales-machine', () => ({
  useGetSalesMachineConfig: vi.fn(),
  useGetSalesMachineMetrics: vi.fn(),
  setSalesMachineStageMap: vi.fn(),
  getGetSalesMachineConfigQueryKey: (a: string) => [`/accounts/${a}/integrations/maquinadevendas/config`],
  getGetSalesMachineMetricsQueryKey: (a: string) => [`/accounts/${a}/sales-machine/metrics`],
}))
vi.mock('@/lib/use-conta-atual', () => ({ useContaAtual: vi.fn() }))

const lerConfig = useGetSalesMachineConfig as unknown as Mock
const lerMetricas = useGetSalesMachineMetrics as unknown as Mock
const gravarMapa = setSalesMachineStageMap as unknown as Mock
const contaAtual = useContaAtual as unknown as Mock

// O Select do Radix mede e captura o ponteiro; o jsdom não faz nenhum dos dois.
beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.releasePointerCapture ??= () => {}
  Element.prototype.scrollIntoView ??= () => {}
})

const etapa = (stage_id: string, stage: string, role?: SalesMachineConfig['stage_map'][number]['role'], suggested = false) => ({
  pipeline_id: stage_id.startsWith('v') ? 'funil-vendas' : 'funil-pos',
  pipeline: stage_id.startsWith('v') ? 'Vendas' : 'Pós-venda',
  stage_id,
  stage,
  role,
  suggested,
})

const CONFIG: SalesMachineConfig = {
  enabled: true,
  unmapped_stages: 2,
  pipelines_without_won: [],
  measuring_since: '2026-07-01T13:00:00Z',
  stage_map: [
    etapa('v1', 'Novo lead', 'novo', true),
    etapa('v2', 'Em atendimento'),
    etapa('v3', 'Ganho', 'ganho', true),
    etapa('p1', 'Entrega', 'novo', true),
    etapa('p2', 'Fechado'),
  ],
}

const degrau = (role: SalesMachineMetrics['funnel'][number]['role'], reached: number, total: number, anterior?: number) => ({
  role,
  reached,
  rate_from_total: reached / total,
  rate_from_previous: anterior === undefined ? undefined : reached / anterior,
})

const METRICAS: SalesMachineMetrics = {
  period: { from: '2026-09-01', to: '2026-09-30', timezone: 'America/Sao_Paulo' },
  funnel: [degrau('novo', 8, 8), degrau('em_conversa', 5, 8, 8), degrau('qualificado', 3, 8, 5), degrau('proposta', 2, 8, 3), degrau('ganho', 2, 8, 2)],
  lost: 1,
  won: { count: 3, value_cents: 200000, without_value: 1, median_days_to_win: 10 },
  first_response: {
    conversations: 5,
    unanswered: 1,
    median_seconds: 240,
    p90_seconds: 1326720,
    within_5min_rate: 0.6,
    by: { ai: { count: 2, median_seconds: 45 }, team: { count: 2, median_seconds: 720 } },
  },
  unmapped_stages: 2,
  measuring_since: '2026-07-01T13:00:00Z',
}

function montar({
  aba,
  config = CONFIG,
  metricas = METRICAS,
  filtros = {},
}: { aba?: AbaDaIntegracao; config?: SalesMachineConfig; metricas?: SalesMachineMetrics; filtros?: FiltrosDoPainel } = {}) {
  lerConfig.mockReturnValue({ data: { data: config, status: 200 }, isError: false })
  lerMetricas.mockReturnValue({ data: { data: metricas, status: 200 }, isPending: false, isError: false })
  const onAba = vi.fn()
  const onFiltros = vi.fn()
  render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ToastProvider>
          <SecaoMaquinaDeVendas accountId="conta-1" aba={aba} onAba={onAba} filtros={filtros} onFiltros={onFiltros} />
        </ToastProvider>
      </I18nextProvider>
    </QueryClientProvider>,
  )
  return { onAba, onFiltros }
}

beforeEach(() => {
  contaAtual.mockReturnValue({ role: 'admin' })
  gravarMapa.mockResolvedValue({ data: CONFIG, status: 200 })
})

afterEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
})

describe('Máquina de Vendas — painel', () => {
  it('mostra os quatro números, o funil e a espera do lead', () => {
    montar()
    expect(screen.getByText('Leads novos').parentElement).toHaveTextContent('8')
    expect(screen.getByText('Conversão').parentElement).toHaveTextContent('25%')
    expect(screen.getByText('2 dos 8 leads do período já fecharam')).toBeInTheDocument()
    expect(screen.getByText('Receita ganha').parentElement).toHaveTextContent(/R\$\s2\.000,00/)
    expect(screen.getByText('1 venda sem valor no card ficou fora da soma')).toBeInTheDocument()
    expect(screen.getByText('1ª resposta (mediana)').parentElement).toHaveTextContent('4 min')
    expect(screen.getByText('60% respondidas em até 5 min')).toBeInTheDocument()

    // O cartão do funil é o pai do cabeçalho dele.
    const funil = screen.getByText('Funil do período').closest('div')?.parentElement as HTMLElement
    expect(within(funil).getByText('Qualificado').parentElement).toHaveTextContent('3 · 37,5% · 60% do anterior')
    expect(within(funil).getByText('Perdidos').parentElement).toHaveTextContent('1')
    expect(within(funil).getByText('Tempo até ganhar (mediana)').parentElement).toHaveTextContent('10 dias')

    expect(screen.getByText('Respondidas pela equipe').parentElement).toHaveTextContent('2 · mediana de 12 min')
    expect(screen.getByText('9 em cada 10 esperaram até').parentElement).toHaveTextContent('15 dias')
  })

  it('pede os números do período, do funil e do canal da URL', () => {
    montar({ filtros: { periodo: '7d', funil: 'funil-vendas', canal: 'instagram' } })
    const [conta, params] = lerMetricas.mock.calls[0] as [string, Record<string, string | undefined>]
    expect(conta).toBe('conta-1')
    expect(params.pipeline_id).toBe('funil-vendas')
    expect(params.channel).toBe('instagram')
    const dias = (new Date(params.to as string).getTime() - new Date(params.from as string).getTime()) / 86400000
    expect(dias).toBe(6)
  })

  it('trocar o período vai para a URL', async () => {
    const usuario = userEvent.setup()
    const { onFiltros } = montar({ filtros: { canal: 'whatsapp' } })
    await usuario.click(screen.getByRole('button', { name: '90 dias' }))
    expect(onFiltros).toHaveBeenCalledWith({ canal: 'whatsapp', periodo: '90d' })
  })

  it('avisa das etapas sem papel e leva até elas', async () => {
    const usuario = userEvent.setup()
    const { onAba } = montar()
    expect(screen.getByText('2 etapas estão sem papel: os leads nelas não avançam no funil abaixo.')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Dar papel às etapas' }))
    expect(onAba).toHaveBeenCalledWith('etapas')
  })

  it('sem valor nos cards, a receita é um traço que diz por quê', () => {
    montar({ metricas: { ...METRICAS, won: { count: 2, value_cents: 0, without_value: 2, median_days_to_win: 3 } } })
    expect(screen.getByText('Receita ganha').parentElement).toHaveTextContent('—')
    expect(screen.getByText('As 2 vendas do período não têm valor no card do Kommo')).toBeInTheDocument()
  })

  it('conta sem histórico diz que ainda não começou a medir', () => {
    montar({ metricas: { ...METRICAS, measuring_since: undefined, unmapped_stages: 0 } })
    expect(screen.getByText(/Ainda não há nenhuma mudança de etapa registrada/)).toBeInTheDocument()
  })

  it('começou a medir no meio do período: avisa a data', () => {
    montar({ metricas: { ...METRICAS, measuring_since: '2026-09-15T15:00:00Z' } })
    expect(screen.getByText(/A Máquina começou a medir em 15 de setembro de 2026/)).toBeInTheDocument()
  })
})

describe('Máquina de Vendas — etapas', () => {
  it('mostra cada funil com o papel das etapas e marca o palpite', () => {
    montar({ aba: 'etapas' })
    const vendas = screen.getByRole('region', { name: 'Vendas' })
    expect(within(vendas).getAllByText('Sugerido')).toHaveLength(2)
    expect(within(vendas).getByRole('combobox', { name: 'Papel da etapa Ganho' })).toHaveTextContent('Ganho')
    expect(within(vendas).getByRole('combobox', { name: 'Papel da etapa Em atendimento' })).toHaveTextContent('Sem papel')
    expect(screen.getByRole('region', { name: 'Pós-venda' })).toBeInTheDocument()
  })

  it('salva o mapa inteiro com o papel escolhido', async () => {
    const usuario = userEvent.setup()
    montar({ aba: 'etapas' })
    await usuario.click(screen.getByRole('combobox', { name: 'Papel da etapa Em atendimento' }))
    await usuario.click(await screen.findByRole('option', { name: 'Em conversa' }))
    await usuario.click(screen.getByRole('button', { name: 'Salvar papéis' }))
    await waitFor(() => expect(gravarMapa).toHaveBeenCalledTimes(1))
    expect(gravarMapa).toHaveBeenCalledWith('conta-1', {
      stage_map: [
        { stage_id: 'v1', role: 'novo' },
        { stage_id: 'v2', role: 'em_conversa' },
        { stage_id: 'v3', role: 'ganho' },
        { stage_id: 'p1', role: 'novo' },
      ],
    })
  })

  it('a recusa do servidor fica na tela, junto das etapas', async () => {
    const usuario = userEvent.setup()
    gravarMapa.mockRejectedValue(
      new ApiError(422, {
        code: 'won_stage_missing',
        error: 'Escolha a etapa em que o negócio é dado como ganho no funil Pós-venda.',
      }),
    )
    montar({ aba: 'etapas' })
    await usuario.click(screen.getByRole('button', { name: 'Salvar papéis' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('no funil Pós-venda')
  })

  it('quem não é admin vê o mapa sem poder mudar', () => {
    contaAtual.mockReturnValue({ role: 'operator' })
    montar({ aba: 'etapas' })
    expect(screen.getByText('Só o administrador da conta muda o papel das etapas.')).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Papel da etapa Ganho' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Salvar papéis' })).not.toBeInTheDocument()
  })
})
