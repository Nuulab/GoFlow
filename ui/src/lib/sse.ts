// Server-Sent Events with reconnection. Used for the trace stream, the
// factory event stream, workflow step output and agent runs.
import { useEffect, useRef, useState } from 'react';
import { connection } from './connection';

export type StreamState = 'connecting' | 'open' | 'closed' | 'error' | 'unavailable';

export interface UseEventSourceOptions<T> {
  url: string | null;
  onMessage: (data: T) => void;
  /** Called once the stream reports [DONE] or the server closes it for good. */
  onDone?: () => void;
  enabled?: boolean;
}

/**
 * Subscribes to an SSE endpoint while mounted. JSON frames are parsed; "[DONE]" ends the stream.
 * EventSource reconnects on its own; after repeated failures the state becomes "error".
 */
export function useEventSource<T>({ url, onMessage, onDone, enabled = true }: UseEventSourceOptions<T>): StreamState {
  const [state, setState] = useState<StreamState>('closed');
  const handler = useRef(onMessage);
  handler.current = onMessage;
  const done = useRef(onDone);
  done.current = onDone;

  useEffect(() => {
    if (!url || !enabled || typeof EventSource === 'undefined') {
      setState('closed');
      return;
    }
    let failures = 0;
    let closed = false;
    setState('connecting');
    const es = new EventSource(url, { withCredentials: true });
    es.onopen = () => {
      failures = 0;
      setState('open');
      connection.reportSuccess();
    };
    es.onmessage = (ev) => {
      if (ev.data === '[DONE]') {
        closed = true;
        es.close();
        setState('closed');
        done.current?.();
        return;
      }
      try {
        handler.current(JSON.parse(ev.data) as T);
      } catch {
        /* ignore malformed frames */
      }
    };
    es.onerror = () => {
      if (closed) return;
      failures++;
      if (es.readyState === EventSource.CLOSED || failures >= 5) {
        setState(failures >= 5 ? 'error' : 'unavailable');
        es.close();
        return;
      }
      setState('connecting');
    };
    return () => {
      closed = true;
      es.close();
    };
  }, [url, enabled]);

  return state;
}

/**
 * POSTs and reads an SSE response body (EventSource only does GET). Yields parsed JSON frames.
 */
export async function* postStream<T>(url: string, body: unknown, signal?: AbortSignal): AsyncGenerator<T> {
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
    body: JSON.stringify(body),
    credentials: 'same-origin',
    signal,
  });
  if (!res.ok || !res.body) {
    let msg = `HTTP ${res.status}`;
    try {
      const j = (await res.json()) as { error?: string };
      if (j.error) msg = j.error;
    } catch {
      /* not JSON */
    }
    throw Object.assign(new Error(msg), { status: res.status });
  }
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split('\n');
    buffer = lines.pop() ?? '';
    for (const line of lines) {
      if (!line.startsWith('data:')) continue;
      const payload = line.slice(5).trim();
      if (!payload || payload === '[DONE]') continue;
      try {
        yield JSON.parse(payload) as T;
      } catch {
        /* skip */
      }
    }
  }
}
