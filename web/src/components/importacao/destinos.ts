import type {
  ImportColumn,
  ImportColumnMapping,
  ImportTarget,
  ImportTargetKind,
  LeadImport,
} from '@/api/gen/model'

/**
 * O destino de uma coluna como UM valor de `<Select>`: `phone`, `field:<id>`,
 * `ignore`. O Select só trabalha com string; o contrato fala `{kind, field_id}`.
 * A conversão mora aqui, num lugar só, para as duas pontas não divergirem.
 */
export type ValorDoDestino = string

export const IGNORAR: ValorDoDestino = 'ignore'

export function valorDoDestino(alvo: ImportTarget | undefined): ValorDoDestino {
  if (!alvo) return IGNORAR
  if (alvo.kind === 'field') return alvo.field_id ? `field:${alvo.field_id}` : IGNORAR
  return alvo.kind
}

export function destinoDoValor(valor: ValorDoDestino): ImportTarget {
  if (valor.startsWith('field:')) return { kind: 'field', field_id: valor.slice('field:'.length) }
  return { kind: valor as ImportTargetKind }
}

/**
 * O mapeamento que a tela abre: o já salvo (quem volta da revisão reencontra o
 * que escolheu) ou, na primeira vez, as sugestões do reconhecimento.
 */
export function mapeamentoInicial(imp: Pick<LeadImport, 'columns' | 'mapping'>): Record<number, ValorDoDestino> {
  const out: Record<number, ValorDoDestino> = {}
  for (const c of imp.columns) out[c.index] = IGNORAR
  if (imp.mapping.length > 0) {
    for (const m of imp.mapping) out[m.column_index] = valorDoDestino(m.target)
    return out
  }
  for (const c of imp.columns) out[c.index] = valorDoDestino(c.suggestion?.target)
  return out
}

export function paraOContrato(escolhas: Record<number, ValorDoDestino>): ImportColumnMapping[] {
  return Object.entries(escolhas)
    .filter(([, v]) => v !== IGNORAR)
    .map(([indice, v]) => ({ column_index: Number(indice), target: destinoDoValor(v) }))
    .sort((a, b) => a.column_index - b.column_index)
}

export type ProblemaDoMapeamento =
  | { tipo: 'sem_telefone' }
  | { tipo: 'destino_repetido'; valor: ValorDoDestino; colunas: number[] }

/**
 * O que impede seguir. Sem coluna de telefone não há lead; e cada destino
 * recebe UMA coluna — duas colunas em "Etapa" não dizem qual vale.
 */
export function problemasDoMapeamento(
  escolhas: Record<number, ValorDoDestino>,
): ProblemaDoMapeamento[] {
  const porDestino = new Map<ValorDoDestino, number[]>()
  for (const [indice, v] of Object.entries(escolhas)) {
    if (v === IGNORAR) continue
    porDestino.set(v, [...(porDestino.get(v) ?? []), Number(indice)])
  }
  const out: ProblemaDoMapeamento[] = []
  if (!porDestino.has('phone')) out.push({ tipo: 'sem_telefone' })
  for (const [valor, colunas] of porDestino) {
    if (colunas.length > 1) out.push({ tipo: 'destino_repetido', valor, colunas })
  }
  return out
}

/** Letra da coluna como a planilha mostra (A, B, …, AA). */
export function letraDaColuna(indice: number): string {
  let n = indice + 1
  let s = ''
  while (n > 0) {
    const r = (n - 1) % 26
    s = String.fromCharCode(65 + r) + s
    n = Math.floor((n - 1) / 26)
  }
  return s
}

/** Rótulo da coluna: o cabeçalho, ou a letra quando o arquivo não tinha. */
export function rotuloDaColuna(c: Pick<ImportColumn, 'index' | 'header'>): string {
  return c.header.trim() !== '' ? c.header : `Coluna ${letraDaColuna(c.index)}`
}
