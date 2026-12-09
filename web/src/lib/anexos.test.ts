import { describe, expect, it } from 'vitest'

import { aceitosNoCanal, juntarAnexos, recusaDoArquivo, tamanhoLegivel, TETO_DE_ANEXO } from '@/lib/anexos'

function arquivo(nome: string, tipo: string, tamanho: number): File {
  const f = new File(['x'], nome, { type: tipo })
  Object.defineProperty(f, 'size', { value: tamanho })
  return f
}

describe('as regras dos anexos, iguais às do servidor', () => {
  it('no WhatsApp vai qualquer arquivo até 16 MB, e nada vazio', () => {
    expect(recusaDoArquivo(arquivo('planilha.xlsx', 'application/vnd.ms-excel', 1000), false)).toBeNull()
    expect(recusaDoArquivo(arquivo('video.mov', 'video/quicktime', TETO_DE_ANEXO), false)).toBeNull()
    expect(recusaDoArquivo(arquivo('grande.pdf', 'application/pdf', TETO_DE_ANEXO + 1), false)?.motivo).toBe('grande')
    expect(recusaDoArquivo(arquivo('vazio.pdf', 'application/pdf', 0), false)?.motivo).toBe('vazio')
    expect(aceitosNoCanal(false)).toBeUndefined()
  })

  it('no Instagram só imagem JPG ou PNG até 8 MB, vídeo e PDF', () => {
    expect(recusaDoArquivo(arquivo('foto.jpg', 'image/jpeg', 8 * 1024 * 1024), true)).toBeNull()
    expect(recusaDoArquivo(arquivo('foto.png', 'image/png', 8 * 1024 * 1024 + 1), true)?.motivo).toBe('imagemGrandeInstagram')
    expect(recusaDoArquivo(arquivo('video.webm', 'video/webm', 1000), true)).toBeNull()
    expect(recusaDoArquivo(arquivo('contrato.pdf', 'application/pdf', 1000), true)).toBeNull()
    expect(recusaDoArquivo(arquivo('figura.webp', 'image/webp', 1000), true)?.motivo).toBe('tipoInstagram')
    expect(recusaDoArquivo(arquivo('planilha.xlsx', 'application/vnd.ms-excel', 1000), true)?.motivo).toBe('tipoInstagram')
    expect(aceitosNoCanal(true)).toBe('image/jpeg,image/png,video/mp4,video/quicktime,video/webm,application/pdf')
  })

  it('o quarto arquivo fica de fora e diz qual foi; os recusados não ocupam lugar', () => {
    const a = arquivo('a.pdf', 'application/pdf', 10)
    const r = juntarAnexos([a, a], [arquivo('vazio.pdf', 'application/pdf', 0), a, arquivo('quarto.pdf', 'application/pdf', 10)], false)
    expect(r.anexos).toHaveLength(3)
    expect(r.recusas).toEqual([
      { motivo: 'vazio', nome: 'vazio.pdf' },
      { motivo: 'demais', nome: 'quarto.pdf' },
    ])
  })

  it('o tamanho aparece como a equipe lê', () => {
    expect(tamanhoLegivel(340 * 1024)).toBe('340 KB')
    expect(tamanhoLegivel(1.25 * 1024 * 1024)).toBe('1,3 MB')
    expect(tamanhoLegivel(10)).toBe('1 KB')
  })
})
