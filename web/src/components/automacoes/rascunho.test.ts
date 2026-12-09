import { describe, expect, it } from 'vitest'

import { ActionType, TriggerType, type TriggerAgendado } from '@/api/gen/model'

import {
  acaoPadrao,
  comDeslocamento,
  configPadrao,
  direcaoDe,
  duracaoDeHoras,
  duracaoDeMinutos,
  horasDaDuracao,
  minutosDaDuracao,
} from './rascunho'

// A conversão do builder tem de bater com a do servidor (automacao_duracao.go).
// Se as duas divergirem, o operador escreve "3 dias" e a regra roda em outro
// prazo — o tipo de erro que só aparece quando o cliente reclama do horário.
describe('duração', () => {
  it('escolhe a maior unidade que divide exato', () => {
    expect(duracaoDeMinutos(0)).toEqual({ valor: 0, unidade: 'minuto' })
    expect(duracaoDeMinutos(90)).toEqual({ valor: 90, unidade: 'minuto' })
    expect(duracaoDeMinutos(120)).toEqual({ valor: 2, unidade: 'hora' })
    expect(duracaoDeMinutos(4320)).toEqual({ valor: 3, unidade: 'dia' })
    expect(duracaoDeMinutos(10080)).toEqual({ valor: 7, unidade: 'dia' })
  })

  it('volta para minutos sem perder nada', () => {
    for (const m of [1, 90, 120, 1440, 4320, 10080, 43200]) {
      expect(minutosDaDuracao(duracaoDeMinutos(m))).toBe(m)
    }
  })

  it('preserva o sinal, que é o antes/depois do gatilho agendado', () => {
    expect(duracaoDeMinutos(-1440)).toEqual({ valor: -1, unidade: 'dia' })
    expect(minutosDaDuracao({ valor: -2, unidade: 'dia' })).toBe(-2880)
  })

  it('arredonda o espelho em horas para cima, com mínimo de 1', () => {
    // Zero hora no espelho significaria "sem espera", e a regra dispararia para
    // todo mundo — daí o piso.
    expect(horasDaDuracao({ valor: 30, unidade: 'minuto' })).toBe(1)
    expect(horasDaDuracao({ valor: 90, unidade: 'minuto' })).toBe(2)
    expect(horasDaDuracao({ valor: 2, unidade: 'dia' })).toBe(48)
    expect(horasDaDuracao(duracaoDeHoras(24))).toBe(24)
  })
})

describe('deslocamento do gatilho agendado', () => {
  const base = configPadrao(TriggerType.agendado) as TriggerAgendado

  it('nasce depois da âncora', () => {
    expect(direcaoDe(base)).toBe('depois')
  })

  it('guarda antes como sinal negativo, nos dois campos', () => {
    const antes = comDeslocamento(base, { valor: 3, unidade: 'dia' }, 'antes')
    expect(antes.deslocamento).toEqual({ valor: -3, unidade: 'dia' })
    expect(antes.offset_minutes).toBe(-4320)
    expect(direcaoDe(antes)).toBe('antes')

    // E trocar de volta não deixa resto do sinal anterior.
    const depois = comDeslocamento(antes, { valor: 3, unidade: 'dia' }, 'depois')
    expect(depois.deslocamento).toEqual({ valor: 3, unidade: 'dia' })
    expect(depois.offset_minutes).toBe(4320)
  })

  it('lê a direção de uma regra do acervo, que só tem o campo em minutos', () => {
    const acervo: TriggerAgendado = {
      trigger_type: TriggerType.agendado,
      anchor_type: base.anchor_type,
      offset_minutes: -120,
    }
    expect(direcaoDe(acervo)).toBe('antes')
    expect(duracaoDeMinutos(acervo.offset_minutes)).toEqual({ valor: -2, unidade: 'hora' })
  })
})

describe('o comentário do Instagram no rascunho', () => {
  it('o gatilho e a resposta privada nascem válidos', () => {
    expect(configPadrao(TriggerType.comentario_instagram)).toEqual({ trigger_type: 'comentario_instagram' })
    expect(acaoPadrao(ActionType.responder_comentario_no_direct)).toEqual({ type: 'responder_comentario_no_direct', text: '' })
  })
})
