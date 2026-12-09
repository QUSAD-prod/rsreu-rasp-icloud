# ---------- 1. frontend ----------
FROM node:22-alpine AS web
WORKDIR /web
COPY frontend/package.json ./
RUN npm install --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# ---------- 2. backend ----------
FROM golang:1.24-alpine AS api
RUN apk add --no-cache git ca-certificates
WORKDIR /src
COPY backend/ ./
# go mod tidy сам добьёт go.sum и транзитивные зависимости
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod tidy && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# ---------- 3. runtime ----------
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=api /out/server /app/server
COPY --from=web /web/dist /app/static
ENV LISTEN=:8080 DATA_DIR=/data STATIC_DIR=/app/static
EXPOSE 8080
ENTRYPOINT ["/app/server"]