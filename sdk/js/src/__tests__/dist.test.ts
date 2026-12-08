/**
 * Builds the package with the real tsup config into a temp directory and checks that the
 * `.` and `./ui` entries share a single implementation of the UI classes in ESM and CJS.
 */
import { mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { build } from 'tsup';
import tsupConfig from '../../tsup.config';

const root = join(__dirname, '..', '..');
let outDir = '';

beforeAll(async () => {
  outDir = mkdtempSync(join(tmpdir(), 'goflow-sdk-dist-'));
  const config = Array.isArray(tsupConfig) ? tsupConfig[0] : tsupConfig;
  await build({
    ...(config as any),
    entry: (config as any).entry.map((e: string) => join(root, e)),
    outDir,
    dts: false,
    sourcemap: false,
    silent: true,
  });
}, 60_000);

afterAll(() => {
  if (outDir) rmSync(outDir, { recursive: true, force: true });
});

/** Run a script in a fresh Node process so the built files load exactly as consumers load them. */
function runNode(args: string[]): any {
  const out = execFileSync(process.execPath, args, { cwd: outDir, encoding: 'utf8' });
  return JSON.parse(out.trim().split('\n').pop()!);
}

const checks = `
  const client = new index.GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false, fetch: () => {} });
  console.log(JSON.stringify({
    sameChat: index.ChatSession === ui.ChatSession,
    sameMonitor: index.PlatformMonitor === ui.PlatformMonitor,
    chatFromIndexIsUi: client.createChat() instanceof ui.ChatSession,
    chatFromUiIsIndex: ui.createChat(client) instanceof index.ChatSession,
    monitorFromIndexIsUi: client.createMonitor() instanceof ui.PlatformMonitor,
    monitorFromUiIsIndex: ui.createMonitor(client) instanceof index.PlatformMonitor,
    hasGoFlowError: typeof index.GoFlowError === 'function',
  }));
`;

const expected = {
  sameChat: true,
  sameMonitor: true,
  chatFromIndexIsUi: true,
  chatFromUiIsIndex: true,
  monitorFromIndexIsUi: true,
  monitorFromUiIsIndex: true,
  hasGoFlowError: true,
};

describe('built entries', () => {
  it('emit a shared chunk for both formats', () => {
    const files = readdirSync(outDir).filter((f) => !f.startsWith('._'));
    expect(files.some((f) => /^chunk-.*\.mjs$/.test(f))).toBe(true);
    expect(files.some((f) => /^chunk-.*\.js$/.test(f))).toBe(true);
  });

  it('ESM: index.mjs and ui.mjs share ChatSession/PlatformMonitor', () => {
    const indexUrl = pathToFileURL(join(outDir, 'index.mjs')).href;
    const uiUrl = pathToFileURL(join(outDir, 'ui.mjs')).href;
    const script = `const index = await import(${JSON.stringify(indexUrl)}); const ui = await import(${JSON.stringify(uiUrl)});${checks}`;
    expect(runNode(['--input-type=module', '-e', script])).toEqual(expected);
  });

  it('CJS: index.js and ui.js share ChatSession/PlatformMonitor', () => {
    const script = `const index = require(${JSON.stringify(join(outDir, 'index.js'))}); const ui = require(${JSON.stringify(join(outDir, 'ui.js'))});${checks}`;
    expect(runNode(['-e', script])).toEqual(expected);
  });
});
