import { DEFAULT_LOCALE } from '@/i18n'
import type { Period } from '@/routes/search'

/**
 * Formatação de data e hora do painel.
 *
 * Existe como módulo próprio por causa da lacuna 29: no v1 o helper de data
 * estava reimplementado em três chunks, com regras de arredondamento
 * diferentes em cada um — a mesma conversa aparecia como "há 1 h" na lista e
 * "há 59 min" no resumo.
 *
 * Tudo aqui delega para o `Intl`. Escrever "há 2 dias" à mão significaria ter
 * texto em português fora do catálogo de i18n e, na primeira tradução, uma
 * tabela de plurais escrita à mão para cada idioma.
 */

const formatadorRelativo = new Intl.RelativeTimeFormat(DEFAULT_LOCALE, {
  numeric: 'auto',
})

const formatadorHora = new Intl.DateTimeFormat(DEFAULT_LOCALE, {
  hour: '2-digit',
  minute: '2-digit',
})

const formatadorDiaLongo = new Intl.DateTimeFormat(DEFAULT_LOCALE, {
  day: '2-digit',
  month: 'long',
  year: 'numeric',
})

const MINUTO = 60
const HORA = 60 * MINUTO
const DIA = 24 * HORA
const MES = 30 * DIA
const ANO = 365 * DIA

/** Converte para `Date` só quando o valor é uma data de verdade. */
function paraData(iso: string | null | undefined): Date | null {
  if (!iso) return null
  const data = new Date(iso)
  return Number.isNaN(data.getTime()) ? null : data
}

/**
 * "há 5 minutos", "ontem", "há 3 meses". Devolve `null` quando não há data —
 * quem chama decide se isso vira um traço ou uma frase (lacuna 05: coluna
 * vazia sem explicação é o que a v1 fazia).
 */
export function formatarRelativo(
  iso: string | null | undefined,
  agora: Date = new Date(),
): string | null {
  const data = paraData(iso)
  if (!data) return null

  const segundos = Math.round((data.getTime() - agora.getTime()) / 1000)
  const absoluto = Math.abs(segundos)

  if (absoluto < MINUTO) return formatadorRelativo.format(segundos, 'second')
  if (absoluto < HORA) {
    return formatadorRelativo.format(Math.round(segundos / MINUTO), 'minute')
  }
  if (absoluto < DIA) {
    return formatadorRelativo.format(Math.round(segundos / HORA), 'hour')
  }
  if (absoluto < MES) {
    return formatadorRelativo.format(Math.round(segundos / DIA), 'day')
  }
  if (absoluto < ANO) {
    return formatadorRelativo.format(Math.round(segundos / MES), 'month')
  }
  return formatadorRelativo.format(Math.round(segundos / ANO), 'year')
}

/**
 * `0:19` — duração de um áudio. Lacuna 09: a v1 cravava esse valor no JSX para
 * todos os áudios, então uma mensagem de dois minutos também aparecia como
 * `0:19`. Aqui o número vem de `media_duration_seconds`.
 */
export function formatarDuracao(
  segundos: number | null | undefined,
): string | null {
  if (segundos === null || segundos === undefined || segundos < 0) return null
  const minutos = Math.floor(segundos / 60)
  const resto = Math.floor(segundos % 60)
  return `${minutos}:${String(resto).padStart(2, '0')}`
}

/** `26 de outubro de 2026` — o dia por extenso, sem hora. */
export function formatarDiaLongo(iso: string | null | undefined): string | null {
  const data = paraData(iso)
  return data ? formatadorDiaLongo.format(data) : null
}

const UNIDADES_DA_ESPERA = [
  { unidade: 'day', segundos: 86400 },
  { unidade: 'hour', segundos: 3600 },
  { unidade: 'minute', segundos: 60 },
] as const

/**
 * `45 s`, `12 min`, `3,5 h`, `2 dias` — quanto alguém esperou. Uma unidade só:
 * no painel o que importa é a ordem de grandeza, e `1 h 3 min 12 s` não se lê
 * de relance. A casa decimal só aparece abaixo de 10, onde ela muda a leitura.
 */
export function formatarEspera(segundos: number | null | undefined): string | null {
  if (segundos === null || segundos === undefined || segundos < 0) return null
  const escolhida = UNIDADES_DA_ESPERA.find((u) => segundos >= u.segundos)
  const valor = escolhida ? segundos / escolhida.segundos : segundos
  const decimais = escolhida && escolhida.unidade !== 'minute' && valor < 10 ? 1 : 0
  return new Intl.NumberFormat(DEFAULT_LOCALE, {
    style: 'unit',
    unit: escolhida?.unidade ?? 'second',
    unitDisplay: 'short',
    maximumFractionDigits: decimais,
  }).format(valor)
}

/** `14:32` — o horário de uma mensagem na thread. */
export function formatarHora(iso: string | null | undefined): string | null {
  const data = paraData(iso)
  return data ? formatadorHora.format(data) : null
}

const formatadorDiaDaSemana = new Intl.DateTimeFormat(DEFAULT_LOCALE, { weekday: 'long' })
const formatadorDiaCurto = new Intl.DateTimeFormat(DEFAULT_LOCALE, { day: 'numeric', month: 'long' })

/**
 * O dia e a hora de algo perto de agora, em partes para o catálogo montar a
 * frase: `{ dia: 'hoje', hora: '14:32' }`, `ontem`, `amanhã`, o dia da semana
 * nos próximos dias e a data fora disso. É o que a fila de envios mostra —
 * "por volta de 14:32" sem o dia engana quem olha às 23h.
 */
export function formatarPrevisao(
  iso: string | null | undefined,
  rotulos: { hoje: string; amanha: string; ontem: string },
  agora: Date = new Date(),
): { dia: string; hora: string } | null {
  const data = paraData(iso)
  if (!data) return null
  const hora = formatadorHora.format(data)
  const inicioDoDia = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const dias = Math.round((inicioDoDia(data) - inicioDoDia(agora)) / (DIA * 1000))
  if (dias === 0) return { dia: rotulos.hoje, hora }
  if (dias === 1) return { dia: rotulos.amanha, hora }
  if (dias === -1) return { dia: rotulos.ontem, hora }
  if (dias > 1 && dias < 7) return { dia: formatadorDiaDaSemana.format(data), hora }
  return { dia: formatadorDiaCurto.format(data), hora }
}

/**
 * `2026-08-06` no fuso do usuário. É a chave que agrupa mensagens por dia:
 * `toISOString()` não serve porque devolve UTC, e uma mensagem das 22h de
 * Brasília cairia no dia seguinte.
 */
export function chaveDoDia(iso: string): string {
  const data = paraData(iso)
  if (!data) return ''
  const mes = String(data.getMonth() + 1).padStart(2, '0')
  const dia = String(data.getDate()).padStart(2, '0')
  return `${data.getFullYear()}-${mes}-${dia}`
}

/**
 * Rótulo do separador de dia da thread (lacuna 09 — a v1 não tinha nenhum).
 * Os textos de "hoje" e "ontem" vêm de fora porque moram no catálogo de i18n.
 */
export function rotuloDoDia(
  iso: string,
  rotulos: { hoje: string; ontem: string },
  agora: Date = new Date(),
): string {
  const data = paraData(iso)
  if (!data) return ''

  const hoje = chaveDoDia(agora.toISOString())
  const ontem = chaveDoDia(
    new Date(agora.getTime() - 24 * 60 * 60 * 1000).toISOString(),
  )
  const chave = chaveDoDia(iso)

  if (chave === hoje) return rotulos.hoje
  if (chave === ontem) return rotulos.ontem
  return formatadorDiaLongo.format(data)
}

/**
 * Traduz o período da URL para o intervalo `from`/`to` que a API espera
 * (`YYYY-MM-DD`). O recorte é feito no servidor — filtrar no cliente sobre a
 * lista inteira é justamente a lacuna 17.
 */
export function intervaloDoPeriodo(
  periodo: Period,
  agora: Date = new Date(),
): { from: string; to: string } {
  const diasAtras: Record<Period, number> = {
    hoje: 0,
    '7d': 6,
    '30d': 29,
    '90d': 89,
  }
  const inicio = new Date(agora)
  inicio.setDate(inicio.getDate() - diasAtras[periodo])

  return {
    from: chaveDoDia(inicio.toISOString()),
    to: chaveDoDia(agora.toISOString()),
  }
}

/**
 * Se AGORA está fora da janela de atendimento.
 *
 * Compara no relógio de quem está olhando, não no fuso do agente: o operador
 * quer saber "a IA responde neste instante?", e para isso a hora local dele e a
 * do servidor coincidem no caso normal — cliente e agente no mesmo país. O fuso
 * do agente continua sendo o que manda no servidor; aqui é só o aviso.
 *
 * Janela que atravessa a meia-noite (22:00–06:00) é tratada, e início igual ao
 * fim significa 24 horas — a mesma regra do dentroDoHorario do servidor.
 */
export function foraDoHorario(inicio?: string, fim?: string, agora = new Date()): boolean {
  const a = emMinutos(inicio)
  const f = emMinutos(fim)
  if (a === null || f === null || a === f) return false
  const m = agora.getHours() * 60 + agora.getMinutes()
  return a < f ? !(m >= a && m < f) : !(m >= a || m < f)
}

function emMinutos(hhmm?: string): number | null {
  const partes = (hhmm ?? '').split(':')
  if (partes.length !== 2) return null
  const h = Number(partes[0])
  const m = Number(partes[1])
  if (!Number.isFinite(h) || !Number.isFinite(m)) return null
  return h * 60 + m
}
