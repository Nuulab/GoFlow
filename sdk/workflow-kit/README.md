# @nuulab/workflow-kit

Embeddable workflow builder for the [GoFlow](https://goflowai.dev) Workflow Kit: let the users of your SaaS build their own automations from actions you define, and see every run.

- **Web Components** for any framework: `<goflow-workflow-editor>`, `<goflow-workflow-runs>`, `<goflow-workflow-list>` (shadow DOM, themeable with CSS custom properties, light/dark/auto).
- **React wrappers** (`@nuulab/workflow-kit/react`), documented usage for Vue, Svelte, Angular and plain HTML.
- **Headless core** (`@nuulab/workflow-kit`): `EditorStore` (undo/redo, dirty state), `validate` (mirror of the server's rules), `variables`, `computeLayout`, `KitClient`, `MockAdapter`.
- **Remote actions** (`@nuulab/workflow-kit/server`): `createActionHandler()` on the Fetch `Request`/`Response`, for Next.js, Hono, Bun, Deno, Workers, and Express via `toNodeHandler()`.

```html
<script type="module" src="/vendor/workflow-kit.js"></script>
<goflow-workflow-editor base-url="https://flows.example.com" workflow-id="wf_123"></goflow-workflow-editor>
<script type="module">
  document.querySelector('goflow-workflow-editor').getToken = () =>
    fetch('/api/goflow/token').then((r) => r.json()).then((t) => t.token);
</script>
```

Your backend mints the short-lived tenant token with the GoFlow API key (`POST /api/workflow-kit/tokens`, or `client.workflowKit.mintToken()` in `@nuulab/goflow`); the browser never sees the API key.

## Sizes

| File | Raw | Gzip |
| --- | --- | --- |
| `dist/workflow-kit.js` (standalone ESM: elements + core + Preact, minified) | 190 KiB | 60 KiB |
| `dist/index.js` (headless core) | 87 KiB | 23 KiB |
| `dist/server.js` | 5 KiB | 2 KiB |

The elements bundle Preact (~4 KiB gzip) inside, so they never conflict with your app's framework. `npm run build` prints current sizes.

## Develop

```bash
npm install
npm test           # vitest: core parity with Go, store, layout, client, mock, server signing, DOM tests of the elements
npm run build      # tsup → dist/
GOFLOW_URL=http://localhost:8080 GOFLOW_API_KEY=… node examples/server.mjs   # demo app on :5175 (?mock works offline)
```

Docs: [Workflow Kit guide](https://goflowai.dev/docs/guide/workflow-kit) · [reference](https://goflowai.dev/docs/api/workflow-kit).
