import { describe, expect, it } from 'vitest'

import { foraDoHorario } from '@/lib/date'

const as = (hora: number, minuto = 0) => new Date(2026, 8, 14, hora, minuto)

// A janela de atendimento é o motivo de silêncio mais fácil de configurar
// errado e o mais difícil de perceber: um cliente salvou 00:00–01:00 achando
// que era 24 horas e a IA ficou muda o dia inteiro, sem aviso em lugar nenhum.
describe('fora do horário de atendimento', () => {
  it('reconhece a janela comercial', () => {
    expect(foraDoHorario('08:00', '19:00', as(14))).toBe(false)
    expect(foraDoHorario('08:00', '19:00', as(7, 59))).toBe(true)
    // O fim é exclusivo, igual ao servidor: às 19:00 em ponto já fechou.
    expect(foraDoHorario('08:00', '19:00', as(19))).toBe(true)
  })

  it('trata a janela que atravessa a meia-noite', () => {
    expect(foraDoHorario('22:00', '06:00', as(23))).toBe(false)
    expect(foraDoHorario('22:00', '06:00', as(3))).toBe(false)
    expect(foraDoHorario('22:00', '06:00', as(12))).toBe(true)
  })

  it('início igual ao fim é atendimento 24 horas', () => {
    expect(foraDoHorario('00:00', '00:00', as(3))).toBe(false)
    expect(foraDoHorario('09:00', '09:00', as(23))).toBe(false)
  })

  it('pega a janela de uma hora que deixou um cliente mudo', () => {
    // 00:00–01:00: atende só a madrugada. É o caso real.
    expect(foraDoHorario('00:00', '01:00', as(14))).toBe(true)
    expect(foraDoHorario('00:00', '01:00', as(0, 30))).toBe(false)
  })

  it('não acusa nada quando o horário não veio', () => {
    expect(foraDoHorario(undefined, undefined, as(14))).toBe(false)
    expect(foraDoHorario('', '19:00', as(14))).toBe(false)
    expect(foraDoHorario('oito', '19:00', as(14))).toBe(false)
  })
})
