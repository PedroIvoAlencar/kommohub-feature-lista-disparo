/**
 * As regras dos anexos do painel, iguais às do servidor (handlers/anexos_tipos.go):
 * até 3 arquivos de até 16 MB; no Instagram, só imagem JPG ou PNG (até 8 MB),
 * vídeo e PDF. O servidor confere tudo de novo — pelo conteúdo, não pelo tipo
 * que o navegador diz. Aqui é só para a equipe saber na hora, antes de subir
 * 16 MB para ouvir um não.
 */

export const MAXIMO_DE_ANEXOS = 3
export const TETO_DE_ANEXO = 16 * 1024 * 1024
export const TETO_DE_IMAGEM_NO_INSTAGRAM = 8 * 1024 * 1024
export const TETO_DA_LEGENDA = 1024

const TIPOS_DO_INSTAGRAM = ['image/jpeg', 'image/png', 'video/mp4', 'video/quicktime', 'video/webm', 'application/pdf']

export type MotivoDaRecusa = 'demais' | 'grande' | 'vazio' | 'tipoInstagram' | 'imagemGrandeInstagram'

export interface RecusaDeAnexo {
  motivo: MotivoDaRecusa
  nome: string
}

/** O `accept` do seletor de arquivos: no WhatsApp vai qualquer arquivo. */
export function aceitosNoCanal(instagram: boolean): string | undefined {
  return instagram ? TIPOS_DO_INSTAGRAM.join(',') : undefined
}

/** Por que este arquivo não vai, ou null se vai. */
export function recusaDoArquivo(arquivo: File, instagram: boolean): RecusaDeAnexo | null {
  const nome = arquivo.name || 'arquivo'
  if (arquivo.size === 0) return { motivo: 'vazio', nome }
  if (arquivo.size > TETO_DE_ANEXO) return { motivo: 'grande', nome }
  if (instagram) {
    if (!TIPOS_DO_INSTAGRAM.includes(arquivo.type)) return { motivo: 'tipoInstagram', nome }
    if (arquivo.type.startsWith('image/') && arquivo.size > TETO_DE_IMAGEM_NO_INSTAGRAM) {
      return { motivo: 'imagemGrandeInstagram', nome }
    }
  }
  return null
}

/**
 * Junta os arquivos escolhidos aos que já estão no rascunho: o que não vai
 * volta em `recusas`, e o que passa de três também — a equipe vê qual ficou de
 * fora em vez de o quarto sumir calado.
 */
export function juntarAnexos(
  atuais: File[],
  novos: File[],
  instagram: boolean,
): { anexos: File[]; recusas: RecusaDeAnexo[] } {
  const anexos = [...atuais]
  const recusas: RecusaDeAnexo[] = []
  for (const arquivo of novos) {
    const recusa = recusaDoArquivo(arquivo, instagram)
    if (recusa) {
      recusas.push(recusa)
    } else if (anexos.length >= MAXIMO_DE_ANEXOS) {
      recusas.push({ motivo: 'demais', nome: arquivo.name || 'arquivo' })
    } else {
      anexos.push(arquivo)
    }
  }
  return { anexos, recusas }
}

/** "340 KB", "1,2 MB" — como a equipe lê. */
export function tamanhoLegivel(bytes: number): string {
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1).replace('.', ',')} MB`
}

/** Chave de idempotência no formato que o servidor aceita. */
export function novaChaveDeEnvio(): string {
  return crypto.randomUUID()
}
