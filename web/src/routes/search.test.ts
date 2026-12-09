import { describe, expect, it } from 'vitest'

import {
  agenteSearchSchema,
  automacoesSearchSchema,
  camposSearchSchema,
  configuracoesSearchSchema,
  conversasSearchSchema,
  integracoesSearchSchema,
  loginSearchSchema,
} from '@/routes/search'

/**
 * O contrato de deep link (lacuna 28 do PLANO-V2).
 *
 * Estes testes existem para travar três promessas:
 *   1. abrir a tela sem nenhum param dá o mesmo resultado que abrir com os
 *      padrões explícitos;
 *   2. URL adulterada não derruba a tela — ela degrada para o padrão;
 *   3. `?tab=ferramentas` realmente decide a aba, em vez de decorar a URL.
 */
describe('search params — agente (4 abas)', () => {
  it('cai em "prompt" quando a URL não traz aba', () => {
    expect(agenteSearchSchema.parse({})).toEqual({ tab: 'prompt' })
  })

  it('respeita a aba vinda da URL', () => {
    expect(agenteSearchSchema.parse({ tab: 'ferramentas' }).tab).toBe(
      'ferramentas',
    )
    expect(agenteSearchSchema.parse({ tab: 'playground' }).tab).toBe(
      'playground',
    )
  })

  it('degrada para o padrão em vez de estourar com aba inexistente', () => {
    expect(agenteSearchSchema.parse({ tab: 'nao-existe' }).tab).toBe('prompt')
  })

  it('carrega a versão do prompt quando informada', () => {
    expect(agenteSearchSchema.parse({ tab: 'prompt', versao: 'v12' })).toEqual({
      tab: 'prompt',
      versao: 'v12',
    })
  })
})

describe('search params — automacoes (2 abas)', () => {
  it('abre em "regras" por padrão', () => {
    const parsed = automacoesSearchSchema.parse({})
    expect(parsed.tab).toBe('regras')
    expect(parsed.apenasAtivas).toBe(false)
  })

  it('abre no filtro "quem a IA atende" quando pedido', () => {
    expect(automacoesSearchSchema.parse({ tab: 'publico' }).tab).toBe('publico')
  })

  it('lê booleano de string, sem cair na armadilha do Boolean("false")', () => {
    expect(
      automacoesSearchSchema.parse({ apenasAtivas: 'true' }).apenasAtivas,
    ).toBe(true)
    expect(
      automacoesSearchSchema.parse({ apenasAtivas: 'false' }).apenasAtivas,
    ).toBe(false)
  })

  it('omite a busca quando vem vazia, para não sujar a URL', () => {
    expect(automacoesSearchSchema.parse({ q: '   ' }).q).toBeUndefined()
    expect(automacoesSearchSchema.parse({ q: ' vip ' }).q).toBe('vip')
  })
})

describe('search params — campos (3 entidades)', () => {
  it('abre em "lead" por padrão', () => {
    expect(camposSearchSchema.parse({}).entidade).toBe('lead')
  })

  it.each(['lead', 'contato', 'empresa'] as const)(
    'aceita a entidade %s vinda da URL',
    (entidade) => {
      expect(camposSearchSchema.parse({ entidade }).entidade).toBe(entidade)
    },
  )

  it('ignora entidade inválida sem quebrar a tela', () => {
    expect(camposSearchSchema.parse({ entidade: 'produto' }).entidade).toBe(
      'lead',
    )
  })

  it('combina entidade, busca e filtro de IA num único link', () => {
    expect(
      camposSearchSchema.parse({
        entidade: 'empresa',
        q: 'CNPJ',
        apenasIa: 'true',
      }),
    ).toEqual({ entidade: 'empresa', q: 'CNPJ', apenasIa: true })
  })
})

describe('search params — login', () => {
  it('preserva o destino interno', () => {
    expect(loginSearchSchema.parse({ redirect: '/conversas?id=42' })).toEqual({
      redirect: '/conversas?id=42',
    })
  })

  it.each(['//evil.com', 'https://evil.com', 'javascript:alert(1)'])(
    'descarta o redirect externo %s (open redirect)',
    (redirect) => {
      expect(loginSearchSchema.parse({ redirect }).redirect).toBeUndefined()
    },
  )
})

describe('search params — configurações', () => {
  it('a seção da IA abre pelo nome novo', () => {
    expect(configuracoesSearchSchema.parse({ secao: 'ia' }).secao).toBe('ia')
  })

  it('o nome antigo (openai) vira a seção da IA, não o padrão', () => {
    expect(configuracoesSearchSchema.parse({ secao: 'openai' }).secao).toBe('ia')
  })

  it('sem seção, ou com uma que não existe, cai no Kommo', () => {
    expect(configuracoesSearchSchema.parse({}).secao).toBe('kommo')
    expect(configuracoesSearchSchema.parse({ secao: 'nao-existe' }).secao).toBe(
      'kommo',
    )
  })
})

describe('search params — integrações', () => {
  it('a volta do serviço com ?conectado=1 vale, mesmo lida como número', () => {
    // O roteador passa cada valor por JSON.parse: "1" chega como 1.
    expect(integracoesSearchSchema.parse({ integracao: 'mercadolivre', conectado: 1 })).toEqual({
      integracao: 'mercadolivre',
      conectado: 1,
    })
    expect(integracoesSearchSchema.parse({ conectado: '1' }).conectado).toBe('1')
  })

  it('integração que não existe não abre detalhe nenhum', () => {
    expect(integracoesSearchSchema.parse({ integracao: 'nao-existe' }).integracao).toBeUndefined()
    expect(integracoesSearchSchema.parse({})).toEqual({})
  })

  it('o motivo da falha passa como veio', () => {
    expect(integracoesSearchSchema.parse({ erro: 'troca_recusada' }).erro).toBe('troca_recusada')
  })
})

describe('search params — inbox por canal', () => {
  it('o canal vai na URL e filtra no servidor; canal desconhecido vira "todos"', () => {
    expect(conversasSearchSchema.parse({ canal: 'mercadolivre' }).canal).toBe('mercadolivre')
    expect(conversasSearchSchema.parse({ canal: 'telegram' }).canal).toBeUndefined()
    expect(conversasSearchSchema.parse({}).canal).toBeUndefined()
  })
})
