// Package agenthost is GoFlow's agent host: the agent session that runs
// inside every sandbox, as a pkg/ai tool loop.
//
// The host builds one agent session from the run context file the runner
// wrote (/run/factory/context.json, the run context plus a settings block):
//
//   - the role's system prompt and its skills, Markdown files from the role
//     bundle (agents/<role>.md and skills/<name>/SKILL.md);
//   - the allowed tools: file tools confined to the worktree (plus /tmp and
//     /out), run_command (argv, no shell, a scrubbed environment, a timeout
//     and an output cap), submit_handoff and report_blocked;
//   - the gatekeeper's MCP tools through pkg/mcp's client, via a local relay
//     on 127.0.0.1 that reads the current MCP token from its file on every
//     request and adds it, so the token never sits in any config and the
//     runner's renewals just work;
//   - the model through a pkg/llm client pointed at the model gateway, again
//     through a relay that adds the run token from its file; the client is
//     built from the role's route (adapter, model id, output limit) and the
//     host refuses to start without a route;
//   - the hooks of pkg/factory/hooks wrapped around every tool, the stop
//     gate around the end of the loop, and the session-start context.
//
// Run drives the loop, writes a JSONL event stream to a Unix socket (the
// runner's /run/factory/events.sock) or a file, reads the runner's messages
// on the same socket (a push_check result, a stop signal for the wall clock
// or a fire), resumes once for the handoff when the agent did not post one,
// writes the handoff to /run/factory/handoff.json and returns the exit code
// (0 done, 10 budget, 11 wall clock, 12 blocked, 1 error).
package agenthost
