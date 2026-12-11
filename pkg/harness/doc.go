// Package harness provides GoFlow's minimalist, embeddable coding-agent harness —
// a Go-native alternative to Pi (pi.dev) with zero bloat and zero dependency on
// pkg/factory.
//
// Architecture:
//   - Four default coding tools: read, write, edit, bash (plus a <500-token prompt).
//   - Tree-structured JSONL sessions (TreeSession): branch from any turn, jump
//     across branches without losing context, and compact older history.
//   - Core Session runtime: streaming tool loops, mid-session model hot-swapping
//     over pkg/gateway, live steering/follow-up queue, and slash commands.
//   - Hot-reloadable extensions: Go Extension interface plus zero-compile
//     JavaScript extensions loaded from .goflow/extensions/*.js via goja.
//   - Three entry points over the same Session: interactive TUI, single-prompt
//     print mode (-p), and headless JSON-RPC 2.0 over stdio (--rpc).
package harness
