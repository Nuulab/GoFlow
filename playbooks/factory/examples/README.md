# Examples

Three runnable programs, one per adoption path. Each compiles with the GoFlow
module as it is today (`go build ./playbooks/...`); none needs build tags.

| Example | Path | Run |
| --- | --- | --- |
| [`receipt-only`](receipt-only) | 1. Take one piece: sign a QA receipt for one head and verify it offline, with only the receipt functions | `go run ./playbooks/factory/examples/receipt-only` |
| [`simulated`](simulated) | 2. Compose: whole missions in-process on a temp git repository, scripted agents, real checks; a `t1` merges by itself, a `t3` waits for a person | `go run ./playbooks/factory/examples/simulated` |
| [`full`](full) | 3. Run the whole factory: everything built today (core, gateway, trace, sandbox, console) behind one HTTP server | `go run ./playbooks/factory/examples/full -demo` |

Run them from a GoFlow checkout. From the downloaded zip, they are references:
`go run github.com/nuulab/goflow/playbooks/factory/examples/simulated@latest`
works once a GoFlow release includes the playbook.

`simulated` and `full` need `git` on `PATH`. No example needs an API key.
