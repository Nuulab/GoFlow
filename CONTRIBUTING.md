# Contributing to GoFlow

Thanks for helping! GoFlow is open source under the [MIT license](LICENSE) and maintained by [Nuulab](https://nuulab.com). This guide covers how to propose a change and what a pull request needs before a maintainer reviews it.

## Before you start

- **Bugs:** open an issue with the bug report form (version, steps to reproduce, logs), or go straight to a pull request if the fix is small and obvious.
- **Features and larger changes:** open a feature request first and wait for a maintainer to agree on the approach. Pull requests that add features nobody discussed, change public APIs, or add dependencies without agreement are likely to be closed.
- **Security problems:** never in a public issue. See [SECURITY.md](SECURITY.md).

## How changes reach `main`

`main` is protected. Nobody, maintainers included, pushes to it directly:

1. Fork the repository (maintainers may use a branch) and make your change on a branch.
2. Open a pull request into `main` using the template.
3. **Automated checks must pass:**
   - **PR description**: a conventional title (`type(scope): summary`) and the What / Why / How was it tested sections filled in.
   - **Go**: `gofmt`, `go mod tidy`, build, vet, and `go test -race` (including the Postgres tests).
   - **Console**, **JS SDK**, **Workflow Kit**, **Docs**: typecheck, tests and builds for each JavaScript package and the docs site.

   For first-time contributors, a maintainer approves the CI run before it starts.
4. **A maintainer reviews and approves**, and every review conversation is resolved. New commits dismiss earlier approvals.
5. A maintainer **squash-merges** it; the pull request title becomes the commit message.

## Development setup

You need **Go 1.26+** and **Node.js 22+**. Redis/DragonflyDB, PostgreSQL and Docker are optional; tests that need them skip unless configured.

```bash
git clone https://github.com/<you>/goflow && cd goflow
go build ./...
go test ./...
```

| Part | Where | Check it like CI does |
| --- | --- | --- |
| Go module, server, CLI, factory | `pkg/`, `cmd/`, `internal/`, `playbooks/` | `gofmt -l .` · `go vet ./...` · `go test -race ./...` |
| Console (embedded UI) | `ui/` → builds into `pkg/console/dist` | `cd ui && npm ci && npm run build && npm test` |
| JS SDK `@nuulab/goflow` | `sdk/js/` | `cd sdk/js && npm ci && npx tsc --noEmit -p . && npx vitest run` |
| `@nuulab/workflow-kit` | `sdk/workflow-kit/` | `cd sdk/workflow-kit && npm ci && npm run typecheck && npx vitest run` |
| Docs site | `docs/` | `cd docs && npm ci && npm run check && npm run typecheck` (`npm run dev` to preview) |

Optional integration tests:

- `GOFLOW_TEST_POSTGRES_URL=postgres://…`: Postgres stores and queue (CI runs these).
- `GOFLOW_TEST_DOCKER=1`: the Docker sandbox driver.
- `GOFLOW_TEST_CHROME=1`: the browser QA recorder.

If you change the console in `ui/`, commit the rebuilt `pkg/console/dist` too, because the Go server embeds it.

## What makes a pull request easy to review

- **One focused change.** Split unrelated fixes into separate pull requests. Smaller pull requests get reviewed faster.
- **Tests.** Bug fixes come with a test that fails without the fix. New behavior comes with tests.
- **Docs.** User-facing changes update the relevant page in `docs/content/docs` and add a line under the unreleased version in [CHANGELOG.md](CHANGELOG.md).
- **Compatibility.** Don't break exported Go APIs, REST routes, CLI flags or SDK exports without discussing it first; see the [versioning policy](docs/content/docs/changelog/versioning.mdx).
- **Style.** `gofmt`ed Go with doc comments on exported identifiers, errors wrapped with context, no new dependencies without agreement, and no secrets or personal data in code, tests or fixtures.
- **Your own work.** Only submit code you have the right to contribute under the MIT license.

## Releases

Maintainers cut releases. Every part of a release shares one version number, and `CHANGELOG.md` records what changed. See [Versioning](docs/content/docs/changelog/versioning.mdx) for the process.

Please follow our [code of conduct](CODE_OF_CONDUCT.md) in issues, pull requests and discussions.
