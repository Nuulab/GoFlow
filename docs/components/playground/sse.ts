/**
 * Minimal Server-Sent Events reader for `fetch` responses. GoFlow streams
 * `data: <json>\n\n` frames; comments and `event:` lines are tolerated.
 */
export async function* readSSE(response: Response, signal?: AbortSignal): AsyncGenerator<unknown> {
  if (!response.body) return;
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = '';
  try {
    while (true) {
      if (signal?.aborted) return;
      const { value, done } = await reader.read();
      if (done) break;
      buffer += value;
      let boundary: number;
      while ((boundary = buffer.search(/\r?\n\r?\n/)) !== -1) {
        const frame = buffer.slice(0, boundary);
        buffer = buffer.slice(boundary).replace(/^\r?\n\r?\n/, '');
        const data = frame
          .split(/\r?\n/)
          .filter((line) => line.startsWith('data:'))
          .map((line) => line.slice(5).trimStart())
          .join('\n');
        if (!data || data === '[DONE]') continue;
        try {
          yield JSON.parse(data);
        } catch {
          yield data;
        }
      }
    }
  } finally {
    reader.releaseLock();
  }
}

/** Replays canned events with a natural cadence for mock mode. */
export async function* replay<T>(events: readonly T[], signal?: AbortSignal, delayMs = 90): AsyncGenerator<T> {
  for (const event of events) {
    if (signal?.aborted) return;
    await sleep(delayMs + Math.random() * delayMs);
    yield event;
  }
}

export function sleep(ms: number) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}
