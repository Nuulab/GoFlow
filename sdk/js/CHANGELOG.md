# Changelog

All notable changes to `@nuulab/goflow` are documented here.

## 0.5.0 - 2026-12-13

### Added

- `ChatMessage.parts` accepts typed text, image, audio and file content through `ContentPart`.
- Generation options include `prompt_cache`, `reasoning_effort` and `thinking_budget`. Embedding options include `dimensions`.
- Usage reports optional cache read, cache write and reasoning token counts. Stream consumers can handle `reasoning-delta` and `tool-delta` events. Update exhaustive switches to cover both.
- `ApiPaths`, `ApiComponents` and `ApiOperations` expose TypeScript types generated from GoFlow's OpenAPI document.

## 0.4.0

### Added

- `client.harness`: framework-agnostic HTTP + SSE controller for `/api/harness` (`createSession`, `listSessions`, `getSession`, `deleteSession`, `prompt`, `steer`, `abort`, `setModel`, `getTree`, `branch`, `label`, `compact`, `reloadExtensions`, `command`, `listTools`, `listExtensions`, `streamEvents`).
- `HarnessRPCClient` and `HarnessLineTransport` exported from the browser-safe main entry `@nuulab/goflow`.
- `@nuulab/goflow/harness-rpc` subpath exporting `spawnHarnessRPC()` for spawning and driving `goflow code --rpc` over stdio in Node, Bun, and Deno.
- Added `use_coding_harness`, `coding_harness_profile`, `coding_harness_extensions`, and `coding_harness_session_dir` to `FactoryHarnessConfig`.

## 0.3.0

### Added

- Full TypeScript types for all 10 GoFlow Factory execution and delivery models (`FactoryExecutionMode`, `FactoryDeliveryMode`, `FactoryHarnessConfig`, `FactoryLoopConfig`, `FactorySwarmConfig`, `FactoryForemanConfig`, `FactoryFleetPolicy`, `FactoryDarkPolicy`, `FactorySelfImprovementConfig`) and mission reports (`harness_report`, `swarm_summary`, `foreman_summary`, `diff_stats`).
- `client.factory.triggers`: list, create, delete, and `ingest()` system events for self-healing CI loops.
- `client.factory.releases`: list, create, get, start, assemble, approve, and reject Release Factory batches.
- `client.factory.optimizations`: list, propose, apply, and rollback Self-Improving Factory optimizations.
- `client.factory.telemetry(projectId)`, `client.factory.comprehensionDebt(projectId)`, and `client.factory.acknowledgeComprehensionDebt(projectId)`.

## 0.2.0

### Added

- `GoFlowError`, exported from both entries, with `status` (HTTP status), `code`, `body`, and the
  server's `{ error }` message. Every failed request throws it, including streaming requests,
  in-stream `error` events (`code: 'stream_error'`), and the workflow webhook route, which may
  answer with plain text. `isGoFlowError(err)` is a type guard.
- `ChannelController.dispose()` removes a channel's handlers and its client listener.
- `MonitorOptions.eventDebounceMs` (default `250`) controls how WebSocket events are coalesced
  into monitor refreshes.
- `Connector.ref` (`<provider>/<name>`).
- `generateObject` accepts `tools`, `tool_choice`, and `max_steps`.
- `client.tools`: tool hub search, describe, call, batch, and code-mode `run` (`/api/tools`), plus
  `client.tools.definitions` for custom tool CRUD and `test` (`/api/tools/definitions`).
- `client.mcp`: list, attach, and detach upstream MCP servers (`/api/mcp/servers`).
- `client.memory`: long-term memory add, list, get, update, delete, `deleteAll` by scope, history,
  and search (`/api/memory`).
- `client.traces`: trace search, trace and span reads, and a live span `stream()` (`/api/traces`).
- `client.factory`: projects, work orders, missions, receipts, approvals, keys, stats, and an
  `events()` stream (`/api/factory/v1`).
- `client.queue.scheduled(limit?)` (`GET /api/queue/scheduled`) and `client.schedules.list()`
  (`GET /api/schedules`).
- Requests answered with `204 No Content` resolve to `undefined` instead of failing to parse JSON.

### Fixed

- `getSnapshot` (and `asSvelteStore`, plus `send`, `reload`, `stop`, `clear`, `setMessages`,
  `start`, `destroy`, `refresh`) are bound, so
  `useSyncExternalStore(chat.subscribe, chat.getSnapshot)` works.
- `ChatSession`: a turn superseded by a new `send()`/`reload()` or by `stop()` can no longer
  change state, so an aborted turn cannot set `status: 'idle'` while the next one streams, and a
  late workspace reply after `stop()` is dropped. Sending no longer flashes
  `submitted → idle → streaming`; a turn goes `submitted → streaming → idle`. The streamed
  assistant message is no longer mutated in place inside a published snapshot.
- Leaving `agent.runStream`, `ai.streamText`, or `workflow.stream` early (`break`, `return`,
  `throw`) cancels the response body and aborts the HTTP request.
- `@nuulab/goflow` and `@nuulab/goflow/ui` share one implementation (a common chunk in ESM and
  CJS), so `instanceof ChatSession` / `PlatformMonitor` works across entry points.
- `client.channel(name)` returns a cached controller per name. Its client listener is attached
  on the first `subscribe` and removed after the last unsubscribe, so repeated calls no longer
  leak listeners.
- The `connected` event fires once per connection. The server's welcome message is still
  delivered to `'*'` listeners.
- `PlatformMonitor` coalesces bursts of WebSocket events into one debounced refresh and never
  runs refreshes concurrently: calls made during a refresh share one follow-up refresh.
- `triggerWorkflowWebhook` is typed `Promise<{ ok: boolean }>`, matching the server.
- `connectors.detach(connector, projectId, environment?)` omits `environment` when it is not
  given, which detaches every environment. It previously defaulted to `'production'`.
- `queue.enqueue(name, data, { delay })` sends `delay` (milliseconds) as `delay_ms`.
- `connectors.listInstallations()` and `connectors.listLinks()` without an argument request the
  unfiltered endpoint, which lists every connector.

### Breaking changes

- Errors are `GoFlowError` instead of plain `Error`. `err.message` is unchanged for JSON errors
  and `instanceof Error` still holds.
- `detach()` without `environment` now detaches every environment. Pass `'production'` to keep
  the old behavior.
- `triggerWorkflowWebhook` resolves to `{ ok: boolean }` instead of `{ status: string }`.
- Built files now include shared `chunk-*.js` / `chunk-*.mjs` files next to the entries.

### Requires server support

- `delay_ms` on `POST /api/queue/enqueue`, `ref` on connector objects, and unfiltered listings
  for `GET /api/connect/installations` and `GET /api/connect/links`. Older servers ignore
  `delay_ms`, omit `ref`, and return `[]` for unfiltered listings.

## 0.1.2

- Version bump.
