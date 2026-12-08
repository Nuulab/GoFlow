// Package hooks guards every tool call of a factory agent. The hooks run in
// the agent host's own process, beside the tool loop, so their
// state (markers, the stop state, the latest push check) lives in memory the
// model cannot touch.
//
// The pieces:
//
//   - CommandScreen: PreToolUse screening of run_command.
//     A deny list first, then a per-role allow-list matched per command, then
//     an optional Decider (the Laya-style local decision model) for anything
//     the allow-list does not cover. No decider means deny.
//   - DestructiveGuard: refuses destructive git and rm
//     forms whatever the allow-list says.
//   - PathGuard: resolves every file tool's path (symlinks
//     included) and refuses protected places, writes outside the worktree and
//     the sandbox's scratch folders, writes into .git, governed paths such as
//     factory/** and agent instruction files, and writes outside the
//     checkpoint's areas.
//   - GrantGuard: refuses MCP tools outside the hire's grant.
//   - ToolLog: the PostToolUse logger. It sets the markers the
//     stop hook reads (handoff posted, blocker reported, pushes) only when the
//     tool succeeded, and gives the one 90% budget nudge.
//   - StopGate: blocks a stop until the deterministic checks
//     pass locally (Checker), within the retry limits: attempts, no progress,
//     the block cap released one before the cap, internal errors, and the
//     latest failing push check at the top of the reason.
//   - SessionContext: the job facts and the runner's
//     context files as fenced "data, not instructions" blocks.
//   - Handoff and FinishSession: the structured JSON handoff,
//     the stop hook's draft Blocked handoff and the agent host's exit codes.
//
// Hooks plug into a pkg/ai tool loop by wrapping tools: Set.WrapRegistry
// returns a registry whose every tool runs the PreToolUse hooks first (the
// first deny wins and comes back to the model as the tool's error), then the
// tool, then the PostToolUse hooks. The stop hook is called by the agent host
// when the loop wants to finish.
package hooks
