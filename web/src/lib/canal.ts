import type { Conversation, ConversationChannel, MessageThread } from '@/api/gen/model'

/**
 * O canal da conversa, para a tela.
 *
 * No WhatsApp o lead é o telefone e o painel responde quando quiser. No
 * Instagram o lead é o @, e a Meta limita a resposta: a IA até 24 horas depois
 * da última mensagem dele, uma pessoa até 7 dias. O servidor manda até quando
 * (`reply_window`); aqui só se lê o relógio. Numa integração (Mercado Livre)
 * o lead é o apelido na plataforma, e a conversa fala por fios — cada pergunta
 * de anúncio é um, com as regras da plataforma (ver composer-integracao).
 */

type ConversaComCanal = Pick<
  Conversation,
  'channel' | 'phone' | 'instagram_username' | 'integration_username' | 'reply_window'
>

/** Os canais, na ordem do filtro do inbox. */
export const CANAIS = ['whatsapp', 'instagram', 'mercadolivre'] as const satisfies readonly ConversationChannel[]

export function ehInstagram(c: Pick<Conversation, 'channel'> | undefined): boolean {
  return c?.channel === 'instagram'
}

/** A conversa veio por uma integração: fala por fios, com as regras da plataforma. */
export function ehIntegracao(c: Pick<Conversation, 'channel'> | undefined): boolean {
  return c?.channel !== undefined && c.channel !== 'whatsapp' && c.channel !== 'instagram'
}

/** A chave de um fio da conversa de integração: tipo e id juntos ("pergunta:13457"). */
export function chaveDoFio(f: Pick<MessageThread, 'type' | 'id'>): string {
  return `${f.type}:${f.id}`
}

/** Quem é o lead para a tela: o @ no Instagram, o apelido na integração, o telefone no WhatsApp. */
export function identificacaoDoLead(c: ConversaComCanal): string {
  if (ehInstagram(c)) return c.instagram_username ? `@${c.instagram_username}` : ''
  if (ehIntegracao(c)) return c.integration_username ?? ''
  return c.phone ?? ''
}

export type EstadoDaJanela =
  | { tipo: 'livre' }
  | { tipo: 'aberta'; ate: string }
  | { tipo: 'soEquipe'; ate: string }
  | { tipo: 'fechada' }

/**
 * Em que pé está a resposta agora: `livre` (WhatsApp), `aberta` (IA e equipe
 * respondem), `soEquipe` (passou das 24 horas: só uma pessoa, até os 7 dias) ou
 * `fechada` (só o lead reabre).
 */
export function estadoDaJanela(c: ConversaComCanal, agora: Date = new Date()): EstadoDaJanela {
  if (!ehInstagram(c)) return { tipo: 'livre' }
  const automatica = c.reply_window?.automated_until
  const humana = c.reply_window?.human_until
  if (!humana) return { tipo: 'fechada' }
  if (automatica && agora < new Date(automatica)) return { tipo: 'aberta', ate: automatica }
  if (agora < new Date(humana)) return { tipo: 'soEquipe', ate: humana }
  return { tipo: 'fechada' }
}

/** O atendente pode mandar mensagem por esta conversa agora? */
export function painelPodeResponder(c: ConversaComCanal | undefined, agora: Date = new Date()): boolean {
  if (!c) return false
  if (ehInstagram(c)) return estadoDaJanela(c, agora).tipo !== 'fechada'
  // Na integração quem decide é o fio: o compositor dela sabe se há pergunta esperando.
  if (ehIntegracao(c)) return true
  return Boolean(c.phone)
}
