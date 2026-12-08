# syntax=docker/dockerfile:1.7
# GoFlow sandbox image: toolchain profile "python".
#   docker build -f images/sandbox-python/Dockerfile \
#     --build-arg GO_BUILDER=golang:1.26-bookworm@sha256:<digest> \
#     --build-arg PY_RUNTIME=python:3.13-slim-bookworm@sha256:<digest> \
#     -t registry.example.com/goflow/sandbox-python:<version> .

ARG GO_BUILDER=golang:1.26-bookworm@sha256:0000000000000000000000000000000000000000000000000000000000000000
ARG PY_RUNTIME=python:3.13-slim-bookworm@sha256:0000000000000000000000000000000000000000000000000000000000000000

FROM ${GO_BUILDER} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/goflow-agent-host ./cmd/goflow-agent-host

FROM ${PY_RUNTIME}
RUN apt-get update \
 && apt-get install -y --no-install-recommends git tar sed ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && pip install --no-cache-dir --upgrade pip ruff pytest \
 && groupadd --gid 10001 agent \
 && useradd --uid 10001 --gid 10001 --home-dir /home/agent --shell /usr/sbin/nologin agent \
 && mkdir -p /work /out /cache /run/factory /opt/factory /home/agent \
 && chown 10001:10001 /work /out /home/agent
COPY --from=build /out/goflow-agent-host /usr/local/bin/goflow-agent-host

# Packages install into a user site in the tmpfs home during the setup step;
# the session imports them offline. A read-only wheelhouse can be mounted at
# /cache/wheels and used with PIP_FIND_LINKS and PIP_NO_INDEX=1.
ENV HOME=/home/agent \
    PIP_CACHE_DIR=/home/agent/.cache/pip \
    PIP_USER=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PYTHONUSERBASE=/home/agent/.local \
    PYTHONDONTWRITEBYTECODE=1

USER 10001:10001
WORKDIR /work
CMD ["sleep", "infinity"]
