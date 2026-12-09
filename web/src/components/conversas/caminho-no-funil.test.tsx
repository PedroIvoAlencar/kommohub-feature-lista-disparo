import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi, type Mock } from 'vitest'

import { useListConversationStageHistory } from '@/api/gen/endpoints/conversations/conversations'
import type { StageMovement } from '@/api/gen/model'
import i18n from '@/i18n'

import { CaminhoNoFunil } from './caminho-no-funil'

vi.mock('@/api/gen/endpoints/conversations/conversations', () => ({
  useListConversationStageHistory: vi.fn(),
}))

const historico = useListConversationStageHistory as unknown as Mock

function movimento(extra: Partial<StageMovement>): StageMovement {
  return {
    id: crypto.randomUUID(),
    from_pipeline: 'Vendas',
    from_stage: 'Entrada',
    to_pipeline: 'Vendas',
    to_stage: 'Negociação',
    origin: 'ia',
    moved_at: '2026-10-20T14:32:00Z',
    ...extra,
  }
}

function montar(itens: StageMovement[] | null) {
  historico.mockReturnValue({
    isPending: itens === null,
    isError: false,
    data: itens === null ? undefined : { items: itens },
  })
  return render(
    <I18nextProvider i18n={i18n}>
      <CaminhoNoFunil accountId="conta-1" conversaId="conv-1" />
    </I18nextProvider>,
  )
}

const linhas = () => within(screen.getByRole('list')).getAllByRole('listitem')
const linha = (i: number) => {
  const l = linhas()[i]
  if (!l) throw new Error(`não há a linha ${i}`)
  return l
}

afterEach(() => historico.mockReset())

describe('caminho no funil', () => {
  it('conta por onde o lead passou, do mais novo ao mais antigo, e quem moveu', () => {
    montar([
      movimento({ from_stage: 'Negociação', to_stage: 'Fechado', origin: 'painel', user_name: 'Márcio' }),
      movimento({ origin: 'ia' }),
      movimento({ from_pipeline: '', from_stage: '', to_stage: 'Entrada', origin: 'entrada' }),
    ])

    const [fechado, negociacao, entrada] = [linha(0), linha(1), linha(2)]
    expect(within(fechado).getByText('Fechado')).toBeTruthy()
    expect(within(fechado).getByText('Márcio')).toBeTruthy()
    expect(within(fechado).getByText(/de Negociação/)).toBeTruthy()
    expect(within(negociacao).getByText('IA')).toBeTruthy()
    expect(within(entrada).getByText('Entrou no funil')).toBeTruthy()
    // A primeira etapa não veio de lugar nenhum.
    expect(within(entrada).queryByText(/^de /)).toBeNull()
  })

  // Quem moveu pelo painel e depois saiu da conta não tem nome: fica "Equipe".
  it('mostra "Equipe" quando o movimento do painel não tem nome', () => {
    montar([movimento({ origin: 'painel' })])
    expect(within(linha(0)).getByText('Equipe')).toBeTruthy()
  })

  it('mostra o funil só quando ele muda', () => {
    montar([movimento({ to_pipeline: 'Pós-venda', to_stage: 'Entregue', origin: 'automacao' })])
    expect(within(linha(0)).getByText('Pós-venda › Entregue')).toBeTruthy()
  })

  it('diz por que um lead antigo não tem caminho', () => {
    montar([])
    expect(screen.getByText(i18n.t('pages.conversas.caminho.vazio'))).toBeTruthy()
  })

  // Carregando, nada de "nenhum movimento": seria uma afirmação falsa.
  it('não aparece enquanto carrega', () => {
    const { container } = montar(null)
    expect(container.textContent).toBe('')
  })

  it('mostra os últimos e abre o resto sob pedido', async () => {
    montar(Array.from({ length: 7 }, (_, i) => movimento({ to_stage: `Etapa ${7 - i}` })))
    expect(linhas()).toHaveLength(5)

    await userEvent.click(screen.getByRole('button', { name: 'Ver os 7 movimentos' }))
    expect(linhas()).toHaveLength(7)
    expect(screen.getByText('Etapa 1')).toBeTruthy()
  })
})
