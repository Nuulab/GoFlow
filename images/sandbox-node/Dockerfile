# syntax=docker/dockerfile:1.7
# GoFlow sandbox image: toolchain profile "node".
# The agent host is Go; Node is here only because the projects this profile
# builds are Node projects (their tests and linters run on it).
#   docker build -f images/sandbox-node/Dockerfile \
#     --build-arg GO_BUILDER=golang:1.26-bookworm@sha256:<digest> \
#     --build-arg NODE_RUNTIME=node:24-bookworm-slim@sha256:<digest> \
#     -t registry.example.com/goflow/sandbox-node:<version> .

ARG GO_BUILDER=golang:1.26-bookworm@sha256:0000000000000000000000000000000000000000000000000000000000000000
ARG NODE_RUNTIME=node:24-bookworm-slim@sha256:0000000000000000000000000000000000000000000000000000000000000000

FROM ${GO_BUILDER} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/goflow-agent-host ./cmd/goflow-agent-host

FROM ${NODE_RUNTIME}
RUN apt-get update \
 && apt-get install -y --no-install-recommends git tar sed ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && (userdel -r node 2>/dev/null || true) \
 && groupadd --gid 10001 agent \
 && useradd --uid 10001 --gid 10001 --home-dir /home/agent --shell /usr/sbin/nologin agent \
 && mkdir -p /work /out /cache /run/factory /opt/factory /home/agent \
 && chown 10001:10001 /work /out /home/agent \
 && corepack enable
COPY --from=build /out/goflow-agent-host /usr/local/bin/goflow-agent-host

# npm's cache is in the tmpfs home; the setup step runs "npm ci
# --ignore-scripts" with the registry reachable, the session is offline.
# A read-only warm cache can be mounted at /cache and named with
# NPM_CONFIG_CACHE=/cache/npm plus --prefer-offline.
ENV HOME=/home/agent \
    NPM_CONFIG_CACHE=/home/agent/.npm \
    NPM_CONFIG_UPDATE_NOTIFIER=false \
    NPM_CONFIG_FUND=false \
    NPM_CONFIG_AUDIT=false \
    NEXT_TELEMETRY_DISABLED=1

USER 10001:10001
WORKDIR /work
CMD ["sleep", "infinity"]
