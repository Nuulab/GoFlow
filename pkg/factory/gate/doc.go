// Package gate is GoFlow's deterministic QA gate. It runs the stages that
// need no model: static,
// unit, bites (mutation of the changed lines) and e2e (replay), each inside a
// sandbox through pkg/factory/sandbox, and writes a gate result with each
// stage's input_digest and the rules_hash.
//
// The stage runner's design:
//
//   - Every step implements GateStep: ID, Mode (enforce or report) and
//     Run(ctx, ChangeSet, *Box) returning an Outcome of Pass, Fail, Error or
//     Skipped. A step judges once; the Runner applies the mode once.
//   - Only Pass passes. An Error is "not tested", never a pass: an enforced
//     stage that errors makes the whole result "error".
//   - The Runner owns timeouts and cleanup: each step runs under its own
//     deadline, a panic becomes an Error, and Cleanup runs whatever happens
//     (the drop guard).
//   - Each stage records an input_digest: SHA-256 over canonical JSON of
//     exactly what it judged (the step, its mode, the rules hash, the head
//     tree and the step's own inputs), so a later run with the same digest
//     can be carried instead of re-run.
//   - The rules_hash names the rules in force (HashRules over the profile and
//     the step configuration, or the policy package's effective hash).
//   - Sign turns a Result into a SignedResult (Ed25519 over the canonical
//     statement) that a receipt issuer can verify and embed: it exposes the
//     statement bytes, the signature and the key id.
//
// Steps provided: CommandStep (the toolchain profile's static and unit
// commands), BitesStep (mutation testing for Go: swap operators on added or
// changed lines, run the package's tests, report the survival rate; bounded
// by a mutant budget and per-mutant timeouts; mutants that do not compile are
// not counted) and E2EStep (a hook for replaying recorded tests).
// ToolchainProfile bundles the commands and images per toolchain.
package gate
