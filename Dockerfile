# syntax=docker/dockerfile:1

# Build stage (corre na plataforma da máquina que constrói e faz cross-compile)
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
RUN set -e; \
    export GOOS="${TARGETOS:-linux}"; \
    if [ -n "${TARGETARCH:-}" ]; then export GOARCH="${TARGETARCH}"; fi; \
    if [ "${GOARCH:-}" = "arm" ] && [ -n "${TARGETVARIANT:-}" ]; then export GOARM="${TARGETVARIANT#v}"; fi; \
    go build -trimpath -ldflags="-s -w" -o /out/pideck ./cmd/pideck

# Runtime stage
FROM alpine:3.20
ARG TARGETARCH
ARG CLOUDFLARED_VERSION=2026.12.2
RUN set -eux; \
    apk add --no-cache ca-certificates docker-cli; \
    case "${TARGETARCH}" in \
      amd64) cf_arch="amd64" ;; \
      arm64) cf_arch="arm64" ;; \
      arm) cf_arch="arm" ;; \
      *) echo "Arquitetura não suportada para cloudflared: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    wget -q -O /usr/local/bin/cloudflared "https://github.com/cloudflare/cloudflared/releases/download/${CLOUDFLARED_VERSION}/cloudflared-linux-${cf_arch}"; \
    chmod +x /usr/local/bin/cloudflared; \
    cloudflared --version
COPY --from=builder /out/pideck /usr/local/bin/pideck
ENV PORT=8000
EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${PORT}/api/health" >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/usr/local/bin/pideck"]
