#!/usr/bin/env node
// A tiny "customer app" backend for the Workflow Kit demo. It plays the part
// of YOUR SaaS server:
//   GET  /             the demo page (plain HTML, no build step)
//   GET  /dist/*       the built @nuulab/workflow-kit bundle
//   GET  /token        mints a short-lived tenant token by calling GoFlow with
//                      the API key, which never reaches the browser
//   POST /actions      remote actions, served with createActionHandler()
//
// Usage (after `npm run build` and starting goflow-server):
//   GOFLOW_URL=http://localhost:8080 GOFLOW_API_KEY=dev-key node examples/server.mjs
//   open http://localhost:5175        (add ?mock to run without GoFlow)
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, join, normalize } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createActionHandler, defineAction, toNodeHandler } from '../dist/server.js';

const here = fileURLToPath(new URL('.', import.meta.url));
const GOFLOW_URL = (process.env.GOFLOW_URL ?? 'http://localhost:8080').replace(/\/$/, '');
const API_KEY = process.env.GOFLOW_API_KEY ?? '';
const PORT = Number(process.env.PORT ?? 5175);
const TENANT = process.env.TENANT ?? 'acme';
const SECRET = process.env.ACTIONS_SECRET ?? 'demo-actions-secret-change-me';
const PUBLIC_URL = process.env.PUBLIC_URL ?? `http://localhost:${PORT}`;

// Remote actions: defined here in JavaScript, run by GoFlow over signed HTTP.
const actions = createActionHandler({
  secret: SECRET,
  actions: [
    defineAction({
      kind: 'acme.lookup_customer',
      name: 'Look up customer',
      category: 'Acme CRM',
      icon: 'user',
      description: 'Finds the customer record in the Acme database.',
      input_schema: { type: 'object', required: ['email'], properties: { email: { type: 'string', title: 'Email', format: 'email' } } },
      output_schema: { type: 'object', properties: { id: { type: 'string' }, name: { type: 'string' }, lifetime_value: { type: 'number' } } },
      handler: ({ input, run }) => ({ id: `cus_${Buffer.from(input.email).toString('hex').slice(0, 8)}`, name: input.email.split('@')[0], lifetime_value: 1240, tenant: run.tenant_id }),
    }),
    defineAction({
      kind: 'acme.send_sms',
      name: 'Send SMS',
      category: 'Acme CRM',
      icon: 'message',
      description: 'Texts a phone number (simulated).',
      input_schema: { type: 'object', required: ['to', 'text'], properties: { to: { type: 'string', title: 'Phone' }, text: { type: 'string', title: 'Message', 'x-widget': 'textarea' } } },
      output_schema: { type: 'object', properties: { sid: { type: 'string' } } },
      handler: ({ input }) => ({ sid: `SM${Date.now().toString(36)}`, to: input.to }),
    }),
  ],
});
const actionsNode = toNodeHandler(actions);

async function goflow(path, body) {
  const res = await fetch(`${GOFLOW_URL}${path}`, { method: 'POST', headers: { Authorization: `Bearer ${API_KEY}`, 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(json.error ?? `${res.status}`);
  return json;
}

const types = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.map': 'application/json', '.css': 'text/css' };

createServer(async (req, res) => {
  const url = new URL(req.url, PUBLIC_URL);
  try {
    if (url.pathname === '/actions') return void (await actionsNode(req, res));
    if (url.pathname === '/token') {
      // In your app: authenticate the user first, then mint a token for THEIR account.
      const tok = await goflow('/api/workflow-kit/tokens', { tenant_id: TENANT, ttl_seconds: 900 });
      res.setHeader('Content-Type', 'application/json');
      return void res.end(JSON.stringify({ token: tok.token, expires_at: tok.expires_at, goflow_url: GOFLOW_URL }));
    }
    const file = url.pathname === '/' ? join(here, 'demo.html') : url.pathname.startsWith('/dist/') ? join(here, '..', normalize(url.pathname).replace(/^(\.\.[/\\])+/, '')) : '';
    if (!file) {
      res.statusCode = 404;
      return void res.end('not found');
    }
    const data = await readFile(file);
    res.setHeader('Content-Type', types[extname(file)] ?? 'application/octet-stream');
    res.end(data);
  } catch (e) {
    res.statusCode = 500;
    res.end(String(e?.message ?? e));
  }
}).listen(PORT, async () => {
  console.log(`demo: ${PUBLIC_URL}   (GoFlow: ${GOFLOW_URL}, tenant: ${TENANT})`);
  if (!API_KEY) return console.log('GOFLOW_API_KEY is not set: open ?mock to use the in-memory demo.');
  try {
    // Register this app's remote actions with GoFlow (once; GoFlow keeps them).
    const list = await fetch(`${GOFLOW_URL}/api/workflow-kit/remotes`, { headers: { Authorization: `Bearer ${API_KEY}` } }).then((r) => r.json());
    if (!list.remotes?.some((r) => r.url === `${PUBLIC_URL}/actions`)) {
      const { remote } = await goflow('/api/workflow-kit/remotes', { url: `${PUBLIC_URL}/actions`, secret: SECRET });
      console.log(`registered remote actions: ${remote.actions.join(', ')}`);
    } else console.log('remote actions already registered');
  } catch (e) {
    console.log(`could not register remote actions: ${e.message}`);
  }
});
