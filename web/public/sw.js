/*
 * Service worker do painel — o mínimo que torna o app instalável e navegável
 * offline, sem NUNCA atrapalhar o dado vivo.
 *
 * Duas regras inegociáveis:
 *
 * 1. /api/ não passa por aqui. O stream SSE de tempo real, o refresh de
 *    sessão e toda chamada de dado saem direto pela rede — cache de API num
 *    painel de atendimento é mentira na tela.
 *
 * 2. Navegação é network-first. O index.html aponta para o bundle com hash do
 *    deploy corrente; servi-lo de cache prenderia o operador numa versão
 *    velha do painel (exatamente o problema que o tempo real teve na
 *    estreia). O cache só responde quando a rede FALHA — offline de verdade.
 *
 * /assets/ é cache-first: o nome tem hash de conteúdo, então nunca fica
 * obsoleto — o que muda de versão muda de nome.
 */

const CACHE_PAGINAS = 'kh-paginas-v1'
const CACHE_ASSETS = 'kh-assets-v1'
const CONHECIDOS = [CACHE_PAGINAS, CACHE_ASSETS]

self.addEventListener('install', (evento) => {
  evento.waitUntil(
    caches
      .open(CACHE_PAGINAS)
      .then((cache) =>
        cache.addAll(['/index.html', '/manifest.webmanifest', '/favicon.svg', '/icone-192.png']),
      )
      .then(() => self.skipWaiting()),
  )
})

self.addEventListener('activate', (evento) => {
  evento.waitUntil(
    caches
      .keys()
      .then((nomes) =>
        Promise.all(nomes.filter((n) => !CONHECIDOS.includes(n)).map((n) => caches.delete(n))),
      )
      .then(() => self.clients.claim()),
  )
})

self.addEventListener('fetch', (evento) => {
  const req = evento.request
  if (req.method !== 'GET') return

  const url = new URL(req.url)
  if (url.origin !== self.location.origin) return
  // Regra 1: dado vivo não passa pelo worker — inclui o stream SSE.
  if (url.pathname.startsWith('/api/')) return

  // Regra 2: navegação vai à rede; o cache é só o paraquedas do offline.
  if (req.mode === 'navigate') {
    evento.respondWith(
      fetch(req)
        .then((resp) => {
          const copia = resp.clone()
          void caches.open(CACHE_PAGINAS).then((cache) => cache.put(req, copia))
          return resp
        })
        .catch(() =>
          caches
            .match(req)
            .then((achado) => achado ?? caches.match('/index.html'))
            .then((achado) => achado ?? Response.error()),
        ),
    )
    return
  }

  // Ativos com hash no nome: imutáveis por construção.
  if (url.pathname.startsWith('/assets/')) {
    evento.respondWith(
      caches.match(req).then(
        (achado) =>
          achado ??
          fetch(req).then((resp) => {
            if (resp.ok) {
              const copia = resp.clone()
              void caches.open(CACHE_ASSETS).then((cache) => cache.put(req, copia))
            }
            return resp
          }),
      ),
    )
  }
})
