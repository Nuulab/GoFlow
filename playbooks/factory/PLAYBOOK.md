# The playbook: building the factory step by step

This is the step-by-step build-out of GoFlow Factory on GoFlow's Go packages.
Each stage adds a slice of the factory that works on its own, so you can stop
after any stage, skip stages you do not need, or swap in your own
implementation of a component as long as it keeps the stage's exit criteria.

Every stage has the same parts:

1. **Goal**: what the stage adds.
2. **Packages**: the components it brings (ids for `goflow factory init --with`), and what you use without them.
3. **Run**: the commands, in order.
4. **Config**: the files and settings it reads.
5. **Verify**: how to see it working.
6. **Exit criteria**: what must hold before you call the stage done.

`goflow factory components` prints the live status of every package; all of
them are built.

| Stage | Adds | Works without |
| --- | --- | --- |
| [0. Scaffold and verify](#stage-0-scaffold-and-verify) | A factory project and its `factory/` folder | – |
| [1. The mission loop](#stage-1-the-mission-loop) | Work orders → missions → signed receipts → merges | every later stage |
| [2. Policy, receipts and audit](#stage-2-policy-receipts-and-audit) | Pure policy, a standalone receipt package, the audit chain | stages 3–8 |
| [3. Platform services](#stage-3-platform-services) | Postgres, a durable queue, identity, secrets, CA, blob storage | stages 4–8 |
| [4. The agents' boundary](#stage-4-the-agents-boundary) | The model gateway service, the MCP gatekeeper, trackers | stages 5–8 |
| [5. The runner plane](#stage-5-the-runner-plane) | Sandboxes, runners, the agent host, hooks, egress | stages 6–8 |
| [6. Gates, evidence and previews](#stage-6-gates-evidence-and-previews) | Deterministic gate stages, evidence, Laya, previews, evals | stages 7–8 |
| [7. Operate](#stage-7-operate) | The sentinel, deploy targets, install, mission zero | stage 8 |
| [8. The desktop](#stage-8-the-desktop) | The desktop app | – |

**Adding a stage to a project you already generated.** Scaffold into a
scratch directory with the stage's components
(`goflow factory init /tmp/next --with <ids>`) and merge its `main.go` and
`docker-compose.yml` into yours. Rerunning `init` on your own project with
`--force` works too, but overwrites every generated file, including your
edits under `factory/`.

---

## Stage 0: Scaffold and verify

**1. Goal.** A factory project with its `factory/` folder and a server that
compiles.

**2. Packages.** `cli` (`cmd/goflow`), and this playbook (`playbooks/factory`),
which is the scaffolder behind `goflow factory init`.

**3. Run.**

```bash
go install github.com/nuulab/goflow/cmd/goflow@latest
goflow factory init my-factory \
  --module example.com/my-factory \
  --execution-mode pipeline \
  --delivery-mode tiered \
  --features harness,self-healing,self-improving \
  --db file \
  --simulated
cd my-factory
go get github.com/nuulab/goflow@latest && go mod tidy
go build ./... && go vet ./...
```

Pick the factory shape you want at scaffold time:

- `--execution-mode`: `pipeline` (default), `loop` (agentic Ralph/dark loop), `swarm` (dynamic peer-to-peer board), or `foreman` (DAG orchestrator with specialist handoffs).
- `--delivery-mode`: `tiered` (default), `pr` (always open a PR, never auto-merge), `release` (batch work orders onto a `release/<key>` staging branch), `fleet` (bounded blast-radius auto-merge), or `dark` (autonomous merge + comprehension debt ledger).
- `--features`: comma-separated `harness`, `self-healing`, `self-improving`, `dark-ack`, `dark-t3`, `skip-review-stages`.
- `--db`: `file` (default), `memory`, `postgres`, `sqlite`, `mysql`, or `redis` (also works with DragonflyDB and Valkey).

**4. Config.** Read every file under `factory/`
([`templates/factory/README.md`](templates/factory/README.md) explains each). Then:

- set `auto_merge_tiers` in `policy/rules.yaml`,
- map your repository's paths to risk tiers in `policy/risk.toml`,
- pick the toolchains your code needs in `checks/catalogue.yaml`.

**5. Verify.** `go build ./...` passes. `git` and Go 1.26 are installed, and
Docker too if you will reach stage 5. `factory/project.json` names a
repository that exists.

**6. Exit criteria.**

- [ ] The project builds and `go vet ./...` is clean.
- [ ] CODEOWNERS covers `factory/` and exactly the `t3` paths of `policy/risk.toml`.

---

## Stage 1: The mission loop

**1. Goal.** Approved work orders become merged code through plan → implement →
validate → critic → QA gate → merge decision, with a signed receipt for the
exact head, all in one process.

**2. Packages.**

| Component | Package |
| --- | --- |
| `core` | `pkg/factory` (`goflow-server`) |
| `gateway` | `pkg/gateway` (+ `pkg/llm/*`) |
| `trace` | `pkg/trace` |
| `console` | `pkg/console` + `ui/` |
| `cli` | `cmd/goflow` (`goflow factory …`) |

**3. Run.**

```bash
go run . &                                        # the generated server
goflow factory project create --file factory/project.json
goflow factory work-order create -p GF -t "Add a status page" \
  -c "The page shows the build status" --tier t1
goflow factory work-order start GF-1 --watch      # plan … qa … merged
goflow factory verify-receipt receipt.json --key key.json --head $(git rev-parse HEAD)
```

Then a `t3` work order: it stops at `awaiting_review` until a person approves
it with `goflow factory approve <approval-id> --by alice`.
[`examples/simulated`](examples/simulated) runs the whole loop in-process.

**4. Config.**

- Project settings (`factory/project.json`): `checks` (copy them from
  `checks/catalogue.yaml`), `auto_merge_tiers`, `shell_allow`, `model`,
  `simulated`.
- Environment: `GOFLOW_API_KEY`, `GOFLOW_CONSOLE_PASSWORD`, provider keys
  (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`; not needed with `--simulated`),
  `GITHUB_TOKEN` for GitHub projects, `OTEL_EXPORTER_OTLP_ENDPOINT` for trace
  export, `GOFLOW_FACTORY_DIR` (state) and `GOFLOW_FACTORY_MODEL` (default
  model).

**5. Verify.** `mission watch` shows the mission pass every stage and end
`merged`. The receipt verifies offline with the public key from
`GET /api/factory/v1/keys`. The console shows the mission and its trace.

**6. Exit criteria.**

- [ ] A simulated `t1` mission merges on a passing receipt with no person involved.
- [ ] A `t3` mission waits for exactly one person; an approval by `agent:…`,
  `system` or `…[bot]` is refused.
- [ ] A failing check blocks the merge whatever the tier; three counted failures
  block the mission with `qa_retries_exhausted`.
- [ ] The receipt verifies offline with the public key and fails for any other head.
- [ ] Every mission has a trace: mission → stage → agent → LLM and tool spans.

---

## Stage 2: Policy, receipts and audit

**1. Goal.** Move the decisions that must never be wrong into small, pure,
table-tested packages, and record every decision in a hash chain.

**2. Packages.**

| Component | Package | Without it |
| --- | --- | --- |
| `policy` | `pkg/factory/policy` | `factory.DecideMerge` in `pkg/factory` |
| `receipt` | `pkg/factory/receipt` | `factory.Signer`, `factory.VerifyReceipt`, `factory.CanonicalJSON` |
| `audit` | `pkg/factory/audit` | the event stream (`/api/factory/v1/events`) |

**3. Run.**

```bash
go run ./playbooks/factory/examples/receipt-only     # sign one head, verify it offline
go test ./pkg/factory/policy/ ./pkg/factory/receipt/ ./pkg/factory/audit/
```

**4. Config.**

- `factory/policy/rules.yaml`: permit rules (the first deny wins; anything not
  allowed is denied), risk tiers, `auto_merge_tiers` and retry limits.
- `factory/policy/risk.toml`: the tier map from path patterns to tiers; the
  highest tier any changed path maps to wins.

Overlays may only tighten, and the rules hash is recorded with every decision.

**5. Verify.** Table tests cover every permit rule. A looser overlay is
refused. A receipt signed by one key that names another fails with
`receipt_unknown_key`. An edited audit record breaks the chain, and
`VerifyChain` reports where.

**6. Exit criteria.**

- [ ] The merge permit is a pure function of the receipt, the tier, the approvals
  and the rules, and records its rules hash.
- [ ] Receipt verification checks, in a fixed order: fields, key id, signature, head.
- [ ] The audit chain verifies end to end.

---

## Stage 3: Platform services

**1. Goal.** Run more than one process: durable shared state, a job queue with
leases, people and tokens, secrets from a store, and certificates for runners.

**2. Packages.**

| Component | Package | Without it |
| --- | --- | --- |
| `pgstore` | `pkg/factory/pgstore` | `factory.NewFileStore` |
| `sqlstore` | `pkg/factory/sqlstore` (SQLite, MySQL, PostgreSQL, CockroachDB, Turso) | `factory.NewFileStore` |
| `redisstore` | `pkg/factory/redisstore` (Redis, DragonflyDB, Valkey) | `factory.NewFileStore` |
| `pgqueue` | `pkg/queue/pgqueue` | `pkg/queue` on Redis or Dragonfly |
| `identity` | `pkg/factory/identity` | `GOFLOW_API_KEY` + console sessions |
| `secrets` | `pkg/factory/secrets` | environment variables |
| `ca` | `pkg/factory/ca` | – |
| `blob` | `pkg/factory/blob` | the state directory |

**3. Run.**

```bash
# PostgreSQL (pgx/v5)
goflow factory init /tmp/next --db postgres --with core,sandbox,console,pgqueue
docker run -d --name factory-postgres -p 5432:5432 \
  -e POSTGRES_USER=goflow -e POSTGRES_PASSWORD=goflow -e POSTGRES_DB=goflow postgres:17-alpine
export GOFLOW_FACTORY_DATABASE_URL='postgres://goflow:goflow@localhost:5432/goflow?sslmode=disable'
go run .                                                                   # migrations run on start

# Or SQLite / MySQL / Turso via pkg/factory/sqlstore, or Redis / DragonflyDB via pkg/factory/redisstore
goflow factory init /tmp/sqlite-factory --db sqlite
goflow factory init /tmp/redis-factory --db redis
```

With the deploy files instead: `docker compose --profile postgres up` in
[`deploy/`](deploy), with `GOFLOW_FACTORY_DATABASE_URL` set on `goflow-server`.

**4. Config.**

- `GOFLOW_FACTORY_DATABASE_URL` switches the factory's store to `pgstore` (for `postgres://`) or `sqlstore` (for SQLite/MySQL/PostgreSQL `database/sql` drivers).
- `GOFLOW_FACTORY_REDIS_URL` switches the factory's store to `redisstore` (Redis, DragonflyDB, or Valkey).
- A secret backend: environment, an AES-GCM encrypted file, Vault KV v2, or an
  exec helper such as the AWS CLI.
- Object storage on the filesystem (signed URLs) or S3-compatible storage.

**5. Verify.** Two server processes share missions. Killing a worker mid-job
releases its lease. A revoked token is refused. No secret appears in the logs.
The Postgres integration tests pass:

```bash
GOFLOW_TEST_POSTGRES_URL='postgres://goflow:goflow@localhost:5432/goflow?sslmode=disable' \
  go test -race ./pkg/factory/pgstore/ ./pkg/queue/pgqueue/
```

**6. Exit criteria.**

- [ ] Restarting any process loses no mission, and a lease is held by one worker at a time.
- [ ] Credentials are read from the secret store, never from files in the repository.

---

## Stage 4: The agents' boundary

**1. Goal.** Provider keys live only in the model gateway. Agents get
short-lived run tokens, metered in weighted tokens against budgets, reach
factory data only through the MCP tools granted to their role, and trackers
stay in sync.

**2. Packages.**

| Component | Package | Without it |
| --- | --- | --- |
| `modelgw` | `pkg/factory/modelgw` (`goflow-modelgw`) | `pkg/gateway` in the server |
| `gatekeeper` | `pkg/factory/gatekeeper` | `pkg/mcp` + `pkg/mcp/toolhub` |
| `integrations` | `pkg/factory/integrations` | GitHub pull requests and statuses in `pkg/factory` |

**3. Run.**

```bash
export ANTHROPIC_API_KEY=… OPENAI_API_KEY=…
export GOFLOW_MODELGW_TOKEN_KEY=$(openssl rand -base64 32)
goflow-modelgw check -registry factory/models          # routes, weights, judging roles
goflow-modelgw serve -config modelgw.yaml
goflow-modelgw mint -config modelgw.yaml -team dev -project GF \
  -routes claude-opus-5-5 -budgets job-1                # a run token to try it
```

**4. Config.**

- `factory/models/registry.yaml`: providers, models and routes. Each route
  lists provider/model targets with traffic weights and token weights for
  budgets; each role names a route, never a model.
- `factory/settings/roles.yaml`: each role's route, tools, MCP grants and budgets.

**5. Verify.** A sandbox without a run token cannot call a model. A call over
budget is refused. An MCP tool not granted to the role is refused and audited.
A judging role on a non-frontier route fails the registry check.

**6. Exit criteria.**

- [ ] No provider key exists outside the gateway process.
- [ ] Every model call is attributed to a mission, a role and a route.

---

## Stage 5: The runner plane

**1. Goal.** Agents run in hardened sandboxes on runner hosts, with no route
out except the egress proxy and no credential inside.

**2. Packages.**

| Component | Package |
| --- | --- |
| `sandbox` | `pkg/factory/sandbox` (`goflow-sandboxd`) |
| `runner` | `pkg/factory/runner` (`goflow-runner`) |
| `agenthost` | `pkg/factory/agenthost` (`goflow-agent-host`) |
| `hooks` | `pkg/factory/hooks` |
| `egress` | `pkg/factory/egress` (`goflow-egress`) |

**3. Run.**

```bash
goflow-sandboxd -config deploy/sandboxd.json -check spec.json   # a sandbox spec against the policy
goflow-egress -config egress.json -check                       # the allow-lists
goflow-agent-host -check                                       # the run context and role bundle
goflow-runner -config runner.json -job job.json                # one job, end to end
```

**4. Config.**

- `deploy/sandboxd.json`: images pinned by digest, mount roots and resource
  ceilings. The policy denies everything it does not list.
- `factory/hooks/hooks.yaml`: command screening, path guards, secret
  redaction and the stop hook.
- `egress.json` and `runner.json`: allow-lists per egress profile, and the
  runner's queue and sandbox settings.

**5. Verify.** A sandbox runs as non-root with every capability dropped and a
read-only root. A spec asking for privileged mode, host namespaces or an
unpinned image is refused before any Docker call. A container that differs
from its spec after creation is destroyed.

**6. Exit criteria.**

- [ ] The runner never holds the Docker socket; only the sandbox driver does.
- [ ] A sandbox reaches only the hosts its egress profile allows.
- [ ] Hooks refuse a shell, a write under `.git` or `factory/`, and an agent that
  stops without its JSON result.

---

## Stage 6: Gates, evidence and previews

**1. Goal.** The QA gate grows beyond project checks: deterministic stages per
toolchain, browser evidence, a local decision service, previews on demand,
and evals for the judging roles.

**2. Packages.**

| Component | Package | Without it |
| --- | --- | --- |
| `gate` | `pkg/factory/gate` | project `checks` run by `pkg/factory` |
| `recorder` | `pkg/factory/recorder` | – |
| `laya` | `pkg/factory/laya` (`goflow-laya`) | – |
| `extract` | `pkg/factory/extract` | – |
| `preview`, `previewproxy` | `pkg/factory/preview`, `pkg/factory/previewproxy` | – |

**3. Run.**

```bash
goflow-laya -addr 127.0.0.1:7801                     # the embedded starter catalogue
goflow factory init /tmp/next --with all             # wiring for gate, recorder and previews
go test ./pkg/factory/gate/ ./pkg/factory/extract/
```

**4. Config.**

- `factory/checks/catalogue.yaml`: the `static`, `unit`, `bites` and `e2e`
  stages per toolchain (`go`, `node`, `python`), each `enforce` or `report`.
- `factory/evals/*.yaml`: one suite per role, including cases the judging
  roles must fail.

**5. Verify.** A check in `report` mode never fails a receipt; an `enforce`
check does. An enforced step that errors makes the result "not tested", never
a pass.

**6. Exit criteria.**

- [ ] The receipt lists every stage's checks, at the exact head.
- [ ] Every judging role has eval cases it must fail; the harness that scores
  them per route is coming.

---

## Stage 7: Operate

**1. Goal.** Run it for real: an outside watchdog, deploy targets, an install,
and the first work order the factory builds for itself.

**2. Packages.**

| Component | Package |
| --- | --- |
| `sentinel` | `pkg/factory/sentinel` (`goflow-sentinel`) |
| `deploy` | `pkg/factory/deploy` |
| `trace` | `pkg/trace` (OTLP export) |

**3. Run.**

```bash
cd playbooks/factory/deploy
export GOFLOW_API_KEY=$(openssl rand -hex 24)
docker compose --profile planes up -d --build          # write ./config/*.yaml first
goflow-sentinel -config config/sentinel.yaml -once -dry-run
```

**4. Config.** [`deploy/docker-compose.yml`](deploy/docker-compose.yml), one
config file per side service under [`deploy/config/`](deploy/config)
(`modelgw.yaml`, `sentinel.yaml`, `egress.json`, `runner.json`), and
`OTEL_EXPORTER_OTLP_ENDPOINT` for traces.

**5. Verify.** Stop `goflow-server`: the sentinel notices. Then run mission
zero, a real work order against the factory's own repository, through the
full loop.

**6. Exit criteria.**

- [ ] Mission zero merges through the QA gate and the merge decision.
- [ ] The security tests pass: no credential in any sandbox, preview or
  browser, and every refusal audited.

---

## Stage 8: The desktop

**1. Goal.** The console as a desktop app, with the token in the OS keychain
and native notifications for "needs you" items.

**2. Packages.** `console` (`pkg/console` + `ui/`) and `desktop` (the Wails v2
shell in `desktop/`, a separate Go module).

**3. Run.**

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
cd desktop
wails doctor          # Go 1.26, Node 22 and the platform's web view
wails build           # builds ../ui, then the app
```

**4. Config.** The factory's URL (`https://…`, plain `http` only for
`localhost`) and an API key or personal access token, entered in the app. The
app checks them against `/api/factory/v1/stats`, then stores the token in the
OS keychain: macOS Keychain, Windows Credential Manager or a Linux Secret
Service.

**5. Verify.** The web view never holds the token: every API call goes
through the Go shell. A pending `t3` approval raises a native notification.

**6. Exit criteria.**

- [ ] The desktop app runs on macOS and Windows against a remote factory, with
  the token stored only in the keychain.
