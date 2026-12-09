import { fileURLToPath, URL } from 'node:url'

import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// Em `docker compose`, a API responde no host `api`; fora do compose, em localhost.
// Nunca embutimos a origem da API no bundle: em dev o proxy resolve, em produção o
// CloudFront/nginx serve `/api` no mesmo domínio. Isso mantém o cookie de refresh
// (httpOnly, SameSite=Strict) same-origin — ver src/lib/auth.ts.
const API_TARGET =
  process.env['VITE_API_PROXY_TARGET'] ?? 'http://localhost:8080'

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    // Roda em container: precisa escutar em 0.0.0.0 para o host alcançar.
    host: true,
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: API_TARGET,
        changeOrigin: true,
        // A API serve na raiz (`/auth/login`), não sob `/api`. O prefixo existe
        // só para o navegador falar same-origin e manter o cookie de refresh;
        // quem encaminha é que tira. O nginx de produção faz o mesmo.
        rewrite: (path) => path.replace(/^\/api/, ''),
        // SSE não pode ser bufferizado pelo proxy.
        ws: false,
      },
    },
  },
  preview: {
    host: true,
    port: 4173,
  },
  build: {
    outDir: 'dist',
    sourcemap: true,
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    globals: false,
    css: false,
    include: ['src/**/*.{test,spec}.{ts,tsx}'],
    // Código gerado pelo orval não tem teste próprio.
    exclude: ['node_modules', 'dist', 'src/api/gen'],
  },
})
