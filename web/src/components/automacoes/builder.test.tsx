import { render, screen } from '@testing-library/react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it, vi } from 'vitest'

import { ActionType, ConditionField, ConditionOperator, TriggerType } from '@/api/gen/model'
import i18n from '@/i18n'

import { DialogoRegra } from './builder'
import { rascunhoNovo } from './rascunho'

// Os catálogos vêm da API. Sem mock, os hooks disparam requisição e o diálogo
// abre vazio — e o que este teste quer ver é o seletor de unidade na tela.
const semItens = { data: undefined, isPending: false, error: null }
vi.mock('@/api/gen/endpoints/cadences/cadences', () => ({
  useListCadences: () => semItens,
}))
vi.mock('@/api/gen/endpoints/fields/fields', () => ({
  useListFields: () => semItens,
  useListTags: () => semItens,
}))
vi.mock('@/api/gen/endpoints/pipelines/pipelines', () => ({
  useListPipelines: () => semItens,
  useListAllStages: () => semItens,
}))
vi.mock('@/api/gen/endpoints/kommo-sync/kommo-sync', () => ({
  useListKommoUsers: () => semItens,
}))
// A equipe da casa alimenta o direcionamento em conta sem Kommo. Sem o mock, o
// hook de verdade pede um QueryClient que este teste não monta.
vi.mock('@/api/gen/endpoints/conversations/conversations', () => ({
  useListAssignees: () => semItens,
}))

function abrir(tt: TriggerType) {
  render(
    <I18nextProvider i18n={i18n}>
      <DialogoRegra
        rascunho={rascunhoNovo(tt)}
        accountId="00000000-0000-0000-0000-000000000001"
        pendente={false}
        onCancelar={() => undefined}
        onSalvar={() => undefined}
      />
    </I18nextProvider>,
  )
}

// O prazo aparece como número + unidade em todo gatilho de tempo. É o teste que
// responde "está na tela?", que nenhum teste de conversão responde.
describe('prazo no builder', () => {
  it.each([
    [TriggerType.sem_resposta, 'Tempo sem resposta'],
    [TriggerType.agendado, 'Quando disparar'],
    [TriggerType.periodico, 'Repetir a cada'],
  ])('mostra valor e unidade no gatilho %s', (tt, rotulo) => {
    abrir(tt)

    expect(screen.getByText(rotulo)).toBeInTheDocument()
    // O select do Radix expõe o valor corrente como combobox.
    const unidades = screen.getAllByRole('combobox')
    expect(unidades.some((u) => /minutos|horas|dias/.test(u.textContent ?? ''))).toBe(true)
    expect(screen.getAllByRole('spinbutton').length).toBeGreaterThan(0)
  })

  it('oferece antes e depois no gatilho agendado', () => {
    abrir(TriggerType.agendado)
    const combos = screen.getAllByRole('combobox')
    expect(combos.some((c) => (c.textContent ?? '').includes('depois da âncora'))).toBe(true)
  })
})

describe('regra de comentário do Instagram', () => {
  it('mostra a dica do gatilho, o link do post e a resposta privada', () => {
    render(
      <I18nextProvider i18n={i18n}>
        <DialogoRegra
          rascunho={{
            ...rascunhoNovo(TriggerType.comentario_instagram),
            conditions: [
              { field: ConditionField.publicacao, operator: ConditionOperator.eq, value: 'https://www.instagram.com/reel/ABC/' },
            ],
            actions: [{ type: ActionType.responder_comentario_no_direct, text: 'Te chamei no Direct!' }],
          }}
          accountId="00000000-0000-0000-0000-000000000001"
          pendente={false}
          onCancelar={() => undefined}
          onSalvar={() => undefined}
        />
      </I18nextProvider>,
    )
    expect(screen.getByText(/Para um post só, adicione a condição/)).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'Publicação do Instagram' })).toHaveValue('https://www.instagram.com/reel/ABC/')
    expect(screen.getByText(/Cole o link do post ou reels/)).toBeInTheDocument()
    expect(screen.getByDisplayValue('Te chamei no Direct!')).toBeInTheDocument()
    expect(screen.getByText('Resposta privada')).toBeInTheDocument()
  })
})
