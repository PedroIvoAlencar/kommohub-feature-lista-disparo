import { describe, expect, it } from 'vitest'

import type { ImportColumn } from '@/api/gen/model'
import {
  IGNORAR,
  letraDaColuna,
  mapeamentoInicial,
  paraOContrato,
  problemasDoMapeamento,
  rotuloDaColuna,
} from '@/components/importacao/destinos'

const COLUNAS: ImportColumn[] = [
  { index: 0, header: 'Nome', samples: [], fill_rate: 1, suggestion: { target: { kind: 'name' }, confidence: 'high', reason: '' } },
  { index: 1, header: 'Celular', samples: [], fill_rate: 1, suggestion: { target: { kind: 'phone' }, confidence: 'high', reason: '' } },
  { index: 2, header: 'Imóvel', samples: [], fill_rate: 1, suggestion: { target: { kind: 'field', field_id: 'c1' }, confidence: 'medium', reason: '' } },
  { index: 3, header: 'Obs', samples: [], fill_rate: 0.2 },
]

describe('mapeamentoInicial', () => {
  it('sem mapeamento salvo, abre com as sugestões do reconhecimento', () => {
    expect(mapeamentoInicial({ columns: COLUNAS, mapping: [] })).toEqual({
      0: 'name',
      1: 'phone',
      2: 'field:c1',
      3: IGNORAR,
    })
  })

  it('com mapeamento salvo, reabre o que a pessoa escolheu — não a sugestão', () => {
    const salvo = mapeamentoInicial({
      columns: COLUNAS,
      mapping: [{ column_index: 3, target: { kind: 'phone' } }],
    })
    expect(salvo).toEqual({ 0: IGNORAR, 1: IGNORAR, 2: IGNORAR, 3: 'phone' })
  })
})

describe('paraOContrato', () => {
  it('manda só o que vai para algum lugar, com o campo pelo id', () => {
    expect(paraOContrato({ 2: 'field:c1', 0: 'name', 3: IGNORAR })).toEqual([
      { column_index: 0, target: { kind: 'name' } },
      { column_index: 2, target: { kind: 'field', field_id: 'c1' } },
    ])
  })
})

describe('problemasDoMapeamento', () => {
  it('sem coluna de telefone não segue', () => {
    expect(problemasDoMapeamento({ 0: 'name', 1: IGNORAR })).toEqual([{ tipo: 'sem_telefone' }])
  })

  it('duas colunas no mesmo destino não seguem — nem no mesmo campo', () => {
    expect(problemasDoMapeamento({ 0: 'phone', 1: 'field:c1', 2: 'field:c1' })).toEqual([
      { tipo: 'destino_repetido', valor: 'field:c1', colunas: [1, 2] },
    ])
  })

  it('ignorar várias colunas não é repetição', () => {
    expect(problemasDoMapeamento({ 0: 'phone', 1: IGNORAR, 2: IGNORAR })).toEqual([])
  })
})

describe('rótulo da coluna', () => {
  it('usa a letra da planilha quando o arquivo não tinha cabeçalho', () => {
    expect(letraDaColuna(0)).toBe('A')
    expect(letraDaColuna(25)).toBe('Z')
    expect(letraDaColuna(26)).toBe('AA')
    expect(rotuloDaColuna({ index: 27, header: '  ' })).toBe('Coluna AB')
    expect(rotuloDaColuna({ index: 0, header: 'Nome' })).toBe('Nome')
  })
})
