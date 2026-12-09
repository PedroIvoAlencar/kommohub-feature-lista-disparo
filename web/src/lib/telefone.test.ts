import { describe, expect, it } from 'vitest'

import { formatarTelefone } from '@/lib/telefone'

describe('formatarTelefone', () => {
  it('celular e fixo brasileiros com DDD, sem o 55', () => {
    expect(formatarTelefone('5531988887777')).toBe('(31) 98888-7777')
    expect(formatarTelefone('553133334444')).toBe('(31) 3333-4444')
  })
  it('estrangeiro e grafias estranhas ficam com o + e os dígitos', () => {
    expect(formatarTelefone('14155550123')).toBe('+14155550123')
    expect(formatarTelefone('')).toBe('')
  })
})
