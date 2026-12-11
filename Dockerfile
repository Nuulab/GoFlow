# syntax=docker/dockerfile:1

# Build stage
FROM golang:1.26-alpine AS builder

WORKDIR /src

# Download modules first for better layer caching.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# goflow-server: standalone server (-mode all|api|worker|scheduler)
# goflow:        the CLI (goflow server/worker/scheduler, mcp, tools, ...)
# Release builds pass --build-arg VERSION=v0.4.0; empty means "v<Release>-dev".
ARG VERSION=
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/nuulab/goflow/pkg/version.Version=${VERSION}" -o /out/goflow-server ./cmd/server \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/nuulab/goflow/pkg/version.Version=${VERSION}" -o /out/goflow ./cmd/goflow

# Runtime stage
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S goflow && adduser -S -G goflow -h /app goflow

WORKDIR /app

COPY --from=builder /out/goflow-server /usr/local/bin/goflow-server
COPY --from=builder /out/goflow /usr/local/bin/goflow
COPY config.example.yaml /app/config.example.yaml

# State written at runtime (.goflow/connect.json, mcp.json, tools.json, workspace
# sessions) lives under /app; mount a volume there to keep it.
RUN mkdir -p /app/.goflow && chown -R goflow:goflow /app

USER goflow:goflow

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
  CMD wget -q --spider http://localhost:8080/health || exit 1

# Default: API + workers + scheduler. Override the mode with -mode or GOFLOW_MODE.
# Set GOFLOW_API_KEY to require "Authorization: Bearer <key>".
ENTRYPOINT ["/usr/local/bin/goflow-server"]
CMD ["-port", "8080"]
