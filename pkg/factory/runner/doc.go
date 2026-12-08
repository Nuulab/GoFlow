// Package runner is GoFlow's runner. One runner process serves one host: it
// pulls jobs from pkg/queue and, for each one:
//
//  1. asks the control plane for the run token and the MCP token (TokenSource);
//  2. decides the sandbox Spec (DecideSpec: the toolchain's image, the
//     worktree, /out, the read-only run folder, the role bundle, the
//     per-sandbox network when an egress proxy is configured);
//  3. creates the sandbox through a sandbox.Provider (the sandboxd Client by
//     default), calls Verify itself and lets the agent start only if the
//     sandbox matches its Spec;
//  4. registers it with the egress proxy in the setup phase and runs the
//     setup step (dependency fetch: the only time package registries are
//     reachable), then switches egress to the session profile;
//  5. writes the run context and the tokens into the run folder (tokens mode
//     0400, written only after setup, never in a Spec or the environment);
//  6. starts goflow-agent-host and reads its JSONL event stream from the Unix
//     socket bind-mounted at /run/factory/events.sock (or from a file),
//     forwarding push-check results and stop signals back on the socket;
//  7. renews the lease (two consecutive failures: the job is lost, the agent
//     is stopped and nothing is pushed) and the MCP token (every 30 minutes,
//     replaced atomically), and enforces the wall clock (it is the only
//     wall-clock authority: signal, grace period, destroy);
//  8. uploads the evidence the agent wrote under /out (EvidenceStore);
//  9. runs the push gate: the agent's commits leave the worktree as a git
//     bundle made by a separate, offline, read-only container, are fetched
//     into a runner-owned repository that has no hooks or filters, checked
//     (branch, ancestry, no merge commits, governed paths, areas, size and
//     count, secret scan including the run's own tokens, trailers, author)
//     and only then pushed (Pusher). No worktree code ever runs on the host;
//  10. revokes the tokens, destroys the sandbox, unregisters it from egress
//     and posts the result (ResultSink).
//
// Every step's cleanup runs whatever happens. Reconcile reaps sandboxes the
// runner does not own any more. HTTPControlPlane talks to a control plane over
// HTTP; LocalControlPlane mints local tokens for single-host development.
package runner
