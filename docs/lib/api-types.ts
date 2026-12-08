export type HttpMethod = 'GET' | 'POST' | 'PUT' | 'DELETE';

export interface ApiParam {
  name: string;
  in: 'path' | 'query';
  required?: boolean;
  description: string;
  /** Value pre-filled in the playground. */
  example?: string;
}

export interface ApiEndpoint {
  /** Stable id used by `<ApiPlayground endpoint="…" />`, e.g. `ai.generate`. */
  id: string;
  /** Must match an `apiGroups[].id`. */
  group: string;
  method: HttpMethod;
  /** Path with `:name` placeholders for path params, e.g. `/api/agents/:id/run`. */
  path: string;
  summary: string;
  description?: string;
  params?: ApiParam[];
  /** Example JSON request body (omit for GET/DELETE without a body). */
  body?: unknown;
  /** Realistic example JSON response, derived from the Go handler. */
  response: unknown;
  /** Set when the endpoint responds with Server-Sent Events. */
  stream?: 'sse';
  /** Example SSE `data:` payloads, replayed in mock mode. */
  streamEvents?: unknown[];
  /** Equivalent `@nuulab/goflow` SDK call (TypeScript). */
  sdk?: string;
  /** Equivalent `goflow` CLI command, when one exists. */
  cli?: string;
}

export interface ApiGroup {
  id: string;
  title: string;
  description: string;
}
