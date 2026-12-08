# syntax=docker/dockerfile:1
# One image with every GoFlow Factory binary that exists in this checkout.
# Build from the GoFlow repository root:
#
#   docker build -f playbooks/factory/deploy/Dockerfile -t goflow-factory:local .
#
# Binaries whose cmd/ directory is not there yet (the runner plane, modelgw,
# laya, sentinel while they are being built) are skipped, so the image always
# builds; the compose files mark those services "NOT BUILT YET".
FROM golang:1.26-alpine AS build
WORKDIR /src
RUN apk add --no-cache git
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Release builds pass --build-arg VERSION=v0.2.0; empty means "v<Release>-dev".
ARG VERSION=
RUN set -e; mkdir -p /out; \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/nuulab/goflow/pkg/version.Version=${VERSION}" -o /out/goflow-server ./cmd/server; \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/nuulab/goflow/pkg/version.Version=${VERSION}" -o /out/goflow ./cmd/goflow; \
    for b in goflow-sandboxd goflow-modelgw goflow-laya goflow-sentinel goflow-runner goflow-egress goflow-agent-host; do \
      if [ -d "cmd/$b" ]; then CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/nuulab/goflow/pkg/version.Version=${VERSION}" -o "/out/$b" "./cmd/$b"; \
      else echo "skip $b: cmd/$b is not built yet"; fi; \
    done; ls -l /out

FROM alpine:3.21
RUN apk add --no-cache ca-certificates git tzdata \
 && addgroup -S goflow && adduser -S -G goflow -h /app goflow
WORKDIR /app
COPY --from=build /out/ /usr/local/bin/
COPY playbooks/factory/templates/factory /app/factory
RUN mkdir -p /app/.goflow /run/goflow && chown -R goflow:goflow /app /run/goflow
USER goflow:goflow
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/goflow-server"]
CMD ["-port", "8080"]
