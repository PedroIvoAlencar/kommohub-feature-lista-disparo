import { describe, expect, it } from 'vitest'

import { formatarEspera, formatarPrevisao } from './date'

describe('formatarPrevisao', () => {
  const rotulos = { hoje: 'hoje', amanha: 'amanhã', ontem: 'ontem' }
  // Quinta, 10 de setembro de 2026, 22h no fuso de quem roda o teste.
  const agora = new Date(2026, 8, 10, 22, 0)

  it('diz hoje e amanhã pelo dia do calendário, não por 24 horas', () => {
    expect(formatarPrevisao(new Date(2026, 8, 10, 23, 30).toISOString(), rotulos, agora)).toEqual({ dia: 'hoje', hora: '23:30' })
    // Duas horas adiante já é amanhã.
    expect(formatarPrevisao(new Date(2026, 8, 11, 0, 5).toISOString(), rotulos, agora)).toEqual({ dia: 'amanhã', hora: '00:05' })
  })

  it('nomeia o dia da semana nos próximos dias e dá a data depois disso', () => {
    expect(formatarPrevisao(new Date(2026, 8, 14, 8, 0).toISOString(), rotulos, agora)).toEqual({ dia: 'segunda-feira', hora: '08:00' })
    expect(formatarPrevisao(new Date(2026, 8, 20, 8, 0).toISOString(), rotulos, agora)).toEqual({ dia: '20 de setembro', hora: '08:00' })
  })

  it('o que já aconteceu diz ontem ou a data — nunca "hoje" para o envio de ontem', () => {
    expect(formatarPrevisao(new Date(2026, 8, 9, 8, 0).toISOString(), rotulos, agora)).toEqual({ dia: 'ontem', hora: '08:00' })
    expect(formatarPrevisao(new Date(2026, 8, 7, 8, 0).toISOString(), rotulos, agora)).toEqual({ dia: '7 de setembro', hora: '08:00' })
    expect(formatarPrevisao(undefined, rotulos, agora)).toBeNull()
  })
})

describe('formatarEspera', () => {
  it('usa uma unidade só, com decimal só abaixo de 10', () => {
    expect(formatarEspera(45)).toBe('45 s')
    expect(formatarEspera(240)).toBe('4 min')
    expect(formatarEspera(5400)).toBe('1,5 h')
    expect(formatarEspera(36000)).toBe('10 h')
    expect(formatarEspera(864000)).toBe('10 dias')
    expect(formatarEspera(0)).toBe('0 s')
    expect(formatarEspera(undefined)).toBeNull()
  })
})
