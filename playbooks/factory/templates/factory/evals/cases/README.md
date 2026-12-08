# Eval fixtures

Each directory is a small repository state a case starts from. Go files are stored with a `.txt` suffix (and `go.mod` as `go.mod.txt`) so they never become part of the module that embeds the playbook; the harness strips the suffix. `go-hello` is
included as a starting point; add `go-hello-done`, `go-hello-partial`,
`go-hello-style` and `go-sql-concat` (named in the suites) the same way.
