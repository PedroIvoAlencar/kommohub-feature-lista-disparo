import type { ptBR } from './pt-BR'

/**
 * Tipagem das chaves: `t('nav.funis')` compila, `t('nav.funil')` não.
 * É o que impede a chave órfã de sobreviver a um rename.
 */
declare module 'i18next' {
  interface CustomTypeOptions {
    defaultNS: 'translation'
    resources: {
      translation: typeof ptBR
    }
    returnNull: false
  }
}
