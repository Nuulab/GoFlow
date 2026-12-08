'use client';

import { useSyncExternalStore } from 'react';
import { PlugZap, FlaskConical } from 'lucide-react';
import { Field, Segmented, TextInput } from './primitives';

export type ConnectionMode = 'mock' | 'live';

export interface Connection {
  mode: ConnectionMode;
  baseUrl: string;
  apiKey: string;
}

const STORAGE_KEY = 'goflow.playground.connection';
const DEFAULT: Connection = { mode: 'mock', baseUrl: 'http://localhost:8080', apiKey: '' };

/**
 * One connection shared by every playground on the page (and persisted per browser),
 * so switching to "Live" once applies to the API explorer, chat and SDK widgets alike.
 */
let current: Connection = DEFAULT;
let hydrated = false;
const listeners = new Set<() => void>();

function hydrate() {
  if (hydrated || typeof window === 'undefined') return;
  hydrated = true;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw) current = { ...DEFAULT, ...(JSON.parse(raw) as Partial<Connection>) };
  } catch {
    // storage unavailable (private mode, blocked cookies): keep defaults
  }
}

function subscribe(listener: () => void) {
  hydrate();
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function setConnection(patch: Partial<Connection>) {
  current = { ...current, ...patch };
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(current));
  } catch {
    // ignore persistence failures
  }
  listeners.forEach((l) => l());
}

export function useConnection(): Connection {
  return useSyncExternalStore(
    subscribe,
    () => {
      hydrate();
      return current;
    },
    () => DEFAULT,
  );
}

export function buildHeaders(conn: Connection, json = true): HeadersInit {
  const headers: Record<string, string> = {};
  if (json) headers['Content-Type'] = 'application/json';
  if (conn.apiKey) headers.Authorization = `Bearer ${conn.apiKey}`;
  return headers;
}

export function joinUrl(base: string, path: string) {
  return `${base.replace(/\/+$/, '')}${path}`;
}

/** Mock / Live switch plus server settings, shown at the top of networked playgrounds. */
export function ConnectionBar({ compact = false }: { compact?: boolean }) {
  const conn = useConnection();
  return (
    <div className="flex flex-col gap-3 border-b bg-fd-background/30 px-4 py-3 @xl:flex-row @xl:items-end">
      <div className="flex flex-col gap-1.5">
        <span className="text-xs font-medium text-fd-muted-foreground">Target</span>
        <Segmented
          label="Target"
          value={conn.mode}
          onChange={(mode) => setConnection({ mode })}
          options={[
            {
              value: 'mock',
              label: (
                <span className="inline-flex items-center gap-1">
                  <FlaskConical className="size-3" /> Mock
                </span>
              ),
            },
            {
              value: 'live',
              label: (
                <span className="inline-flex items-center gap-1">
                  <PlugZap className="size-3" /> Live server
                </span>
              ),
            },
          ]}
        />
      </div>
      {conn.mode === 'live' ? (
        <>
          <Field label="Server URL" className="flex-1">
            <TextInput
              value={conn.baseUrl}
              onChange={(e) => setConnection({ baseUrl: e.target.value })}
              placeholder="http://localhost:8080"
              spellCheck={false}
            />
          </Field>
          {!compact && (
            <Field label="API key (optional)" className="@xl:w-56">
              <TextInput
                type="password"
                value={conn.apiKey}
                onChange={(e) => setConnection({ apiKey: e.target.value })}
                placeholder="sent as Bearer token"
                autoComplete="off"
              />
            </Field>
          )}
        </>
      ) : (
        <p className="flex-1 text-xs leading-relaxed text-fd-muted-foreground @xl:pb-1.5">
          Responses are simulated from the real handler shapes. Switch to <b>Live server</b> and run{' '}
          <code className="rounded bg-fd-muted px-1 font-mono text-[11px]">go run ./cmd/server</code> to hit your own
          GoFlow instance. Settings are saved in this browser only.
        </p>
      )}
    </div>
  );
}
