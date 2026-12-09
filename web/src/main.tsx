import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import { App } from '@/App'

import './index.css'

const container = document.getElementById('root')
if (!container) {
  throw new Error('Elemento #root não encontrado em index.html')
}

createRoot(container).render(
  <StrictMode>
    <App />
  </StrictMode>,
)

// PWA: só em produção — em dev o worker cacharia bundles do Vite e cada
// mudança viraria caça-fantasma. updateViaCache none: o navegador rebusca o
// sw.js na rede a cada navegação, então versão nova de worker entra sozinha.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker
      .register('/sw.js', { updateViaCache: 'none' })
      .catch(() => {
        // Sem worker o painel funciona igual — só perde instalação e offline.
      })
  })
}
