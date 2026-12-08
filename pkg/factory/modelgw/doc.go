// Package modelgw is a model gateway for sandboxed agents: the only path
// from a sandbox to a model, and the only process that holds provider keys.
//
// It is built on GoFlow's pkg/gateway (provider
// registry, key custody, per-attempt llm trace spans, provider stats) and
// pkg/llm/{anthropic,openai,gemini} (the translated wire formats).
//
// A caller presents a run token (TokenSigner: HMAC-SHA256, one job's team,
// project, routes, budget chain, output cap and priority, at most four
// hours, revocable) instead of a key. Personal access tokens and anything
// that looks like a provider key are refused. For every call the server:
//
//   - checks the token, the route (the request's model must be one of the
//     token's routes, active, inside the project's ModelPolicy) and the
//     request policy (output cap, no server-side tools, no remote
//     connectors, store:false on Responses);
//   - reserves the call's maximum in weighted tokens on every budget of the
//     chain (BudgetStore), refusing with 403 problem+json code
//     budget_exhausted when any budget has no room, and settles the
//     measured weighted tokens after the call;
//   - waits for a slot in the per-team and per-route in-flight limits, in a
//     three-class priority queue with aging (Limiter);
//   - routes through pkg/gateway to the route's provider. When the caller's
//     wire format is the route's own (Anthropic Messages on an anthropic
//     route, Chat Completions on an openai_chat or aggregator route,
//     Responses on an openai_responses route) the body passes through byte
//     for byte, streamed unbuffered; otherwise it is translated through
//     core.ModelRequest and the route's pkg/llm client, and anything the
//     route cannot carry is refused (request_not_allowed, rule
//     unsupported_feature), never dropped, except the route's strips;
//   - normalises usage into five classes (uncached input, 5-minute and
//     1-hour cache writes, cache reads, output) and weighs them per size tier;
//   - writes a transcript (TranscriptSink, JSONLSink) and a CallRecord, and
//     records llm trace spans through pkg/gateway plus an http span.
//
// Clients need only a base URL: Claude Code and the Anthropic SDKs
// (ANTHROPIC_BASE_URL, with the run token as ANTHROPIC_AUTH_TOKEN or the
// API key), the OpenAI SDKs (base_url .../v1, the run token as the API key)
// and GoFlow's pkg/llm clients (WithBaseURL). Keys never appear in
// responses, logs or transcripts.
package modelgw
