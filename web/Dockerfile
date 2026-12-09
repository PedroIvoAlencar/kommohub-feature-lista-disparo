# Build de produção do SPA. O `docker compose` de dev NÃO usa este arquivo —
# lá o serviço `web` sobe a imagem node crua com o Vite dev server.
# Este Dockerfile é para o CI: gera o estático que vai para S3/CloudFront, e a
# imagem nginx serve como alternativa (ou preview local do build real).

# ── build ────────────────────────────────────────────────────────────────────
FROM node:24-alpine AS build

WORKDIR /app

# Camada de dependências separada: só invalida quando o lockfile muda.
COPY package.json package-lock.json ./
RUN npm ci

COPY . .

# `build` roda `tsc --noEmit && vite build`: erro de tipo quebra a imagem.
RUN npm run build

# ── runtime ──────────────────────────────────────────────────────────────────
FROM nginx:1.29-alpine AS runtime

# Fallback de SPA: qualquer rota do TanStack Router devolve index.html.
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html

# nginx:alpine já traz o usuário `nginx`; a imagem oficial faz o drop de
# privilégio depois do bind na 80. Em Fargate a task roda atrás do ALB.
EXPOSE 80

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1/healthz || exit 1

CMD ["nginx", "-g", "daemon off;"]
