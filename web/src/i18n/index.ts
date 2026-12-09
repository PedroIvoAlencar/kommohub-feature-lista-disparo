import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'

import { ptBR } from './pt-BR'

export const DEFAULT_LOCALE = 'pt-BR'

export const resources = {
  'pt-BR': { translation: ptBR },
} as const

void i18n.use(initReactI18next).init({
  resources,
  lng: DEFAULT_LOCALE,
  fallbackLng: DEFAULT_LOCALE,
  defaultNS: 'translation',
  interpolation: {
    // React já escapa por padrão.
    escapeValue: false,
  },
  returnNull: false,
})

export default i18n
