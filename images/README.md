# GoFlow sandbox images

One image per toolchain profile. The runner (`pkg/factory/runner`) picks the
image from the job's toolchain (`Config.Images`), the sandbox driver
(`goflow-sandboxd`, `pkg/factory/sandbox`) creates the container from it, and
the runner starts `goflow-agent-host` inside. There is no Node in the agent
harness: the agent host is a static Go binary. Node and Python appear only in
the profiles whose projects need them to build and test.

| Image | Profile | Toolchain | Setup step (registries reachable) | Session (offline) |
| --- | --- | --- | --- | --- |
| `sandbox-go` | `go` | Go 1.26 | `go mod download` into the tmpfs `GOMODCACHE` | `gofmt`, `go vet`, `go test` from the cache |
| `sandbox-node` | `node` | Node 24, npm, corepack | `npm ci --ignore-scripts` | lint, typecheck, tests |
| `sandbox-python` | `python` | Python 3.13, pip, ruff, pytest | `pip install -r requirements.txt` (user site) | `ruff`, `pytest` |

The commands are `gate.GoProfile()`, `gate.NodeProfile()` and
`gate.PythonProfile()` in `pkg/factory/gate`; the stop hook runs the same
`static` and `unit` commands locally.

## What every image guarantees

- **Non-root.** A user `agent` with uid and gid 10001, the only user the
  sandbox policy allows (`sandbox.DefaultUser`). The image's `USER` is
  10001:10001 and nothing in it is setuid.
- **The paths the runner mounts exist:** `/work` (the worktree, read-write),
  `/out` (evidence, read-write), `/run/factory` (the read-only run folder:
  `context.json`, `token/run.jwt`, `token/mcp.jwt`, plus the writable
  `handoff.json` and `events.sock` bound over it), `/opt/factory` (the role
  bundle, read-only) and `/cache` (an optional read-only dependency cache).
  `/tmp` and `/home/agent` are tmpfs; the root filesystem is read-only.
- **The tools the sandbox driver needs:** `/bin/sh`, `tar` (file transfer),
  `sleep` (the keep-alive), `setsid`, `nohup`, `mkfifo` and GNU `sed`
  (coreutils), and `git` (the agent commits; the push gate's export container
  runs `git bundle create`).
- **`goflow-agent-host` at `/usr/local/bin`.** The runner starts it with
  `-context /run/factory/context.json -bundle /opt/factory`.
- **No secrets.** Nothing is baked in. Tokens reach a sandbox only as files
  in its run folder, written by the runner after the setup step.
- **An offline dependency cache.** Caches live in the tmpfs home and are
  filled by the runner's setup step, the only time the egress proxy lets the
  sandbox reach a package registry (the `setup` phase of its egress
  profile). The agent's session then builds offline. For hosts that want no
  registry traffic at all, mount a warm read-only cache at `/cache` (a Go
  module cache, an npm cache or a wheelhouse) and point the toolchain at it
  (`GOFLAGS=-mod=mod GOPROXY=off GOMODCACHE=/cache/go/mod`,
  `NPM_CONFIG_CACHE=/cache/npm` with `--prefer-offline`,
  `PIP_NO_INDEX=1 PIP_FIND_LINKS=/cache/wheels`).

## Pinning base images by digest

The sandbox policy only admits images pinned by digest
(`Policy.ImageDigests`, or `Policy.ImageRegistries` without
`AllowUnpinnedImages`), and the build must be reproducible too, so every
`FROM` takes its base image from a build argument whose default is a
**placeholder digest of 64 zeros**. A placeholder never pulls, so an
unpinned build fails instead of silently taking whatever a tag points at
today.

Resolve the real digests when you cut a release and pass them in:

```sh
docker buildx imagetools inspect golang:1.26-bookworm --format '{{json .Manifest.Digest}}'
docker buildx imagetools inspect node:24-bookworm-slim --format '{{json .Manifest.Digest}}'
docker buildx imagetools inspect python:3.13-slim-bookworm --format '{{json .Manifest.Digest}}'
```

```sh
GO=golang:1.26-bookworm@sha256:<digest>
docker build -f images/sandbox-go/Dockerfile \
  --build-arg GO_BUILDER=$GO --build-arg GO_RUNTIME=$GO \
  -t registry.example.com/goflow/sandbox-go:2026.12.0 .

docker build -f images/sandbox-node/Dockerfile \
  --build-arg GO_BUILDER=$GO --build-arg NODE_RUNTIME=node:24-bookworm-slim@sha256:<digest> \
  -t registry.example.com/goflow/sandbox-node:2026.12.0 .

docker build -f images/sandbox-python/Dockerfile \
  --build-arg GO_BUILDER=$GO --build-arg PY_RUNTIME=python:3.13-slim-bookworm@sha256:<digest> \
  -t registry.example.com/goflow/sandbox-python:2026.12.0 .
```

Build from the repository root (the build stage compiles
`./cmd/goflow-agent-host`). Push the images, then record **their** digests,
not their tags, in the sandbox policy and the runner configuration:

```json
{ "images": { "go": "registry.example.com/goflow/sandbox-go@sha256:<digest>" } }
```

A scheduled rebuild (nightly or weekly) picks up base-image security fixes;
each rebuild produces new digests that go through the same review as any
other policy change.

## The gate image

The push gate's offline export container and the roleless `gate1` jobs need
only `git` and the toolchain, so a profile image doubles as the gate image
(`PushGate.Image`): use `sandbox-go` for Go projects. The export runs with no
network, the worktree read-only and the same hardening as every sandbox.
