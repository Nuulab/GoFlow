// Package factory is GoFlow Factory, the software factory by Nuulab that
// turns approved work orders into merged, tested and reviewed code.
//
// The pieces:
//
//   - A Project binds a repository (GitHub owner/name, or a local git path)
//     with its required checks, the risk tiers that may merge automatically,
//     the commands agents may run and the model they use.
//   - A WorkOrder (key like GF-12) is one piece of work with acceptance
//     criteria and a risk tier t0–t3. Its status follows the work order
//     state machine (new, approved, ready, planning, in_mission,
//     in_review, done, blocked, cancelled).
//   - A Mission is one start of a work order. It runs as a durable
//     pkg/workflow run through the stages plan, implement, validate, critic,
//     qa and merge, on its own git worktree and branch factory/<wo-key>-<n>.
//   - The qa stage is the QA gate: it runs the project's checks at the exact
//     head commit and issues a Receipt signed with Ed25519 over canonical
//     JSON. A receipt is only valid for its head_sha.
//   - The merge decision (DecideMerge, a pure function) merges t0–t2 work on
//     a passing, verified, fresh receipt, and defers t3 work to exactly one
//     person's Approval of the receipt and the diff. A rule never fabricates
//     an approval, never relabels a failure and never force-merges.
//   - A failing stage goes back to the builder (a fixer) up to RetryLimit
//     counted failures, then the mission is blocked with
//     qa_retries_exhausted for a person.
//
// Agents are pkg/ai ToolLoopAgents on a pkg/gateway model, with tools
// confined to the mission's workspace. Simulated mode swaps the model for a
// scripted one so the whole loop runs without API keys.
//
// Every state change is published on an in-process event bus (served as
// server-sent events by Handler), and every mission is traced with pkg/trace:
// one span of kind "mission" with one span of kind "stage" per stage run.
package factory
