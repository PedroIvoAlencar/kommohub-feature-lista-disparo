import { describe, expect, it } from 'vitest'

import { chaveDoFio, ehIntegracao, estadoDaJanela, identificacaoDoLead, painelPodeResponder } from './canal'

const agora = new Date('2026-09-29T12:00:00Z')
const horasDepois = (h: number) => new Date(agora.getTime() + h * 3_600_000).toISOString()

describe('o canal da conversa na tela', () => {
  it('identifica o lead pelo @ no Instagram e pelo telefone no WhatsApp', () => {
    expect(identificacaoDoLead({ channel: 'instagram', phone: '5531988887777', instagram_username: 'maria' })).toBe('@maria')
    expect(identificacaoDoLead({ channel: 'whatsapp', phone: '5531988887777' })).toBe('5531988887777')
    // Sem canal é conversa antiga: WhatsApp.
    expect(identificacaoDoLead({ phone: '5531988887777' })).toBe('5531988887777')
  })

  it('o WhatsApp não tem janela; o Instagram segue o que o servidor mandou', () => {
    expect(estadoDaJanela({ channel: 'whatsapp', phone: '1' }, agora)).toEqual({ tipo: 'livre' })
    const janela = { automated_until: horasDepois(2), human_until: horasDepois(150) }
    expect(estadoDaJanela({ channel: 'instagram', phone: '', reply_window: janela }, agora)).toEqual({ tipo: 'aberta', ate: janela.automated_until })
    const passou = { automated_until: horasDepois(-1), human_until: horasDepois(100) }
    expect(estadoDaJanela({ channel: 'instagram', phone: '', reply_window: passou }, agora)).toEqual({ tipo: 'soEquipe', ate: passou.human_until })
    const fechou = { automated_until: horasDepois(-150), human_until: horasDepois(-1) }
    expect(estadoDaJanela({ channel: 'instagram', phone: '', reply_window: fechou }, agora)).toEqual({ tipo: 'fechada' })
    // Sem janela: o lead nunca escreveu no Direct.
    expect(estadoDaJanela({ channel: 'instagram', phone: '' }, agora)).toEqual({ tipo: 'fechada' })
  })

  it('o painel responde no WhatsApp com telefone, e no Instagram até os 7 dias', () => {
    expect(painelPodeResponder({ channel: 'whatsapp', phone: '' }, agora)).toBe(false)
    expect(painelPodeResponder({ channel: 'instagram', phone: '', reply_window: { automated_until: horasDepois(-1), human_until: horasDepois(1) } }, agora)).toBe(true)
    expect(painelPodeResponder({ channel: 'instagram', phone: '', reply_window: { human_until: horasDepois(-1) } }, agora)).toBe(false)
    expect(painelPodeResponder(undefined, agora)).toBe(false)
  })
})

describe('a conversa que veio por integração', () => {
  const ml = { channel: 'mercadolivre' as const, phone: '', integration_username: 'JOAO.COMPRAS' }

  it('é integração só fora do WhatsApp e do Instagram', () => {
    expect(ehIntegracao(ml)).toBe(true)
    expect(ehIntegracao({ channel: 'whatsapp' })).toBe(false)
    expect(ehIntegracao({ channel: 'instagram' })).toBe(false)
    expect(ehIntegracao({})).toBe(false)
  })

  it('o lead é o apelido na plataforma, sem janela, e quem decide se dá para responder é o fio', () => {
    expect(identificacaoDoLead(ml)).toBe('JOAO.COMPRAS')
    expect(estadoDaJanela(ml, agora)).toEqual({ tipo: 'livre' })
    // Sem telefone o painel ainda responde: a resposta vai para a pergunta.
    expect(painelPodeResponder(ml, agora)).toBe(true)
  })

  it('o fio se identifica por tipo e id', () => {
    expect(chaveDoFio({ type: 'pergunta', id: '13457' })).toBe('pergunta:13457')
  })
})
