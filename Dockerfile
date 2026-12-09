# syntax=docker/dockerfile:1

# ---------------------------------------------------------------- build
FROM golang:1.26-alpine AS build
WORKDIR /src

RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api        ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/worker     ./cmd/worker && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/migrate    ./cmd/migrate && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/uazapistub ./cmd/uazapistub

# ---------------------------------------------------------------- dev (hot reload)
# Usado só pelo docker-compose. Monta o código como volume e recompila a cada save.
FROM golang:1.26-alpine AS dev
WORKDIR /src
RUN apk add --no-cache ca-certificates git curl && \
    go install github.com/air-verse/air@latest
COPY go.mod go.sum ./
RUN go mod download
ENTRYPOINT ["air"]

# ---------------------------------------------------------------- runtime
# Uma imagem para os quatro binários; o comando escolhe qual roda.
FROM gcr.io/distroless/static-debian12:nonroot AS runtime
COPY --from=build /out/api        /api
COPY --from=build /out/worker     /worker
COPY --from=build /out/migrate    /migrate
COPY --from=build /out/uazapistub /uazapistub
COPY --from=build /src/migrations /migrations
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/api"]
