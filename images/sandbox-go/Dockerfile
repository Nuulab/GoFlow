# syntax=docker/dockerfile:1.7
# GoFlow sandbox image: toolchain profile "go".
# Build from the repository root:
#   docker build -f images/sandbox-go/Dockerfile \
#     --build-arg GO_BUILDER=golang:1.26-bookworm@sha256:<digest> \
#     --build-arg GO_RUNTIME=golang:1.26-bookworm@sha256:<digest> \
#     -t registry.example.com/goflow/sandbox-go:<version> .
# The defaults below are placeholders and do not pull: pin real digests
# (see images/README.md).

ARG GO_BUILDER=golang:1.26-bookworm@sha256:0000000000000000000000000000000000000000000000000000000000000000
ARG GO_RUNTIME=golang:1.26-bookworm@sha256:0000000000000000000000000000000000000000000000000000000000000000

# ---- build goflow-agent-host (static, no cgo) ----
FROM ${GO_BUILDER} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/goflow-agent-host ./cmd/goflow-agent-host

# ---- runtime ----
FROM ${GO_RUNTIME}
# The tools the sandbox driver and the agent need, nothing else: git, tar,
# coreutils (setsid, nohup, mkfifo), sed, CA certificates.
RUN apt-get update \
 && apt-get install -y --no-install-recommends git tar sed ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 agent \
 && useradd --uid 10001 --gid 10001 --home-dir /home/agent --shell /usr/sbin/nologin agent \
 && mkdir -p /work /out /cache /run/factory /opt/factory /home/agent \
 && chown 10001:10001 /work /out /home/agent
COPY --from=build /out/goflow-agent-host /usr/local/bin/goflow-agent-host

# Module and build caches live in the sandbox's tmpfs home; the runner's
# setup step (the only time the Go proxy is reachable) fills the module
# cache, and the agent's session builds offline from it. A read-only warm
# cache can be mounted at /cache (GOFLAGS=-modcacherw is not needed).
ENV HOME=/home/agent \
    GOMODCACHE=/home/agent/go/pkg/mod \
    GOCACHE=/home/agent/.cache/go-build \
    GOFLAGS=-mod=mod \
    GOTOOLCHAIN=local \
    GOTELEMETRY=off \
    CGO_ENABLED=0

USER 10001:10001
WORKDIR /work
# The sandbox provider replaces the entrypoint with its keep-alive; the
# runner starts goflow-agent-host inside with -context and -bundle.
CMD ["sleep", "infinity"]
