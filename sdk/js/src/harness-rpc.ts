/**
 * Node / Bun / Deno child-process launcher for `goflow code --rpc`.
 *
 * Imported from `@nuulab/goflow/harness-rpc` so browser bundles importing
 * `@nuulab/goflow` remain 100% free of Node built-in modules.
 */

import {
  HarnessRPCClient,
  type HarnessLineTransport,
  type HarnessProfile,
} from './harness-core';

export * from './harness-core';

export interface SpawnHarnessRPCOptions {
  /** Path to the goflow binary (default: `'goflow'`). */
  binary?: string;
  /** Workspace directory passed via `--cwd`. */
  cwd?: string;
  /** Model spec passed via `--model` (e.g. `'anthropic/claude-opus-5-5'`). */
  model?: string;
  /** Safety profile: `'yolo'` (default) or `'safe'`. */
  profile?: HarnessProfile;
  /** JSONL session file path (`--session`). */
  session?: string;
  /** Keep session in memory (`--no-session`). */
  noSession?: boolean;
  /** Extra extension directories (`--ext-dir`). */
  extDirs?: string[];
  /** Disable `.goflow/extensions/*.js` (`--no-extensions`). */
  noExtensions?: boolean;
  /** Override default minimalist system prompt (`--system`). */
  systemPrompt?: string;
  /** Maximum LLM/tool loop iterations (`--max-turns`). */
  maxTurns?: number;
  /** Additional CLI args appended after `code --rpc`. */
  extraArgs?: string[];
  /** Environment variables merged onto `process.env`. */
  env?: Record<string, string | undefined>;
}

/** Minimal structural handle for the spawned `goflow code --rpc` child process. */
export interface HarnessChildProcess {
  readonly pid?: number;
  readonly killed: boolean;
  readonly stdin: { write(chunk: string): boolean; end(): void };
  readonly stdout: unknown;
  readonly stderr: unknown;
  kill(signal?: string | number): boolean;
  on(event: string, listener: (...args: unknown[]) => void): unknown;
}

export interface SpawnedHarnessRPC {
  client: HarnessRPCClient;
  process: HarnessChildProcess;
  /** Close RPC client and terminate the child process. */
  close(): void;
}

/**
 * Spawn `goflow code --rpc` and connect a typed HarnessRPCClient over stdio.
 * Works in Node 18+, Bun, and Deno without bundling Node built-ins into browser builds.
 */
export async function spawnHarnessRPC(options: SpawnHarnessRPCOptions = {}): Promise<SpawnedHarnessRPC> {
  const cpMod = 'node:child_process';
  const rlMod = 'node:readline';
  const { spawn } = (await import(/* @vite-ignore */ cpMod)) as {
    spawn: (
      cmd: string,
      args: string[],
      opts: Record<string, unknown>
    ) => HarnessChildProcess;
  };
  const { createInterface } = (await import(/* @vite-ignore */ rlMod)) as {
    createInterface: (opts: { input: unknown; crlfDelay?: number }) => {
      on(event: 'line', cb: (line: string) => void): void;
      close(): void;
    };
  };

  const binary = options.binary ?? 'goflow';
  const args: string[] = ['code', '--rpc'];

  if (options.cwd) args.push('--cwd', options.cwd);
  if (options.model) args.push('--model', options.model);
  if (options.profile) args.push('--profile', options.profile);
  if (options.session) args.push('--session', options.session);
  if (options.noSession) args.push('--no-session');
  if (options.noExtensions) args.push('--no-extensions');
  if (options.systemPrompt) args.push('--system', options.systemPrompt);
  if (options.maxTurns !== undefined) args.push('--max-turns', String(options.maxTurns));
  for (const dir of options.extDirs ?? []) {
    args.push('--ext-dir', dir);
  }
  if (options.extraArgs?.length) {
    args.push(...options.extraArgs);
  }

  const baseEnv = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process?.env;
  const child = spawn(binary, args, {
    cwd: options.cwd,
    env: options.env ? { ...(baseEnv ?? {}), ...options.env } : baseEnv,
    stdio: ['pipe', 'pipe', 'pipe'],
  });

  const rl = createInterface({ input: child.stdout, crlfDelay: Infinity });
  const listeners = new Set<(line: string) => void>();
  rl.on('line', (line: string) => {
    for (const fn of listeners) {
      fn(line);
    }
  });

  const transport: HarnessLineTransport = {
    send(line: string) {
      child.stdin.write(line + '\n');
    },
    onLine(handler: (line: string) => void) {
      listeners.add(handler);
      return () => {
        listeners.delete(handler);
      };
    },
    close() {
      rl.close();
      try {
        child.stdin.end();
      } catch {
        // ignore if already closed
      }
      if (!child.killed) {
        child.kill();
      }
    },
  };

  const client = new HarnessRPCClient(transport);
  child.on('exit', () => {
    client.close();
  });

  return {
    client,
    process: child,
    close() {
      client.close();
    },
  };
}
