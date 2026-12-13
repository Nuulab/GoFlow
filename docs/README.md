# GoFlow docs

The documentation site for GoFlow: Next.js 16, Fumadocs 16 and Tailwind CSS 4.

```bash
pnpm install --frozen-lockfile
pnpm run dev        # http://localhost:3000
pnpm run build      # production build
pnpm run check:csp  # check the production build on a temporary loopback port
pnpm run check      # validate MDX, components, frontmatter and /docs links
pnpm run typecheck  # Next route types + tsc
```

## Content Security Policy

The proxy creates a unique script nonce for each HTML response. Next.js renders HTML per request so its scripts and the theme initializer match the policy. Keep HTML out of shared caches and preserve the CSP header at the reverse proxy. Static assets, Markdown and generated social images can still be cached.

The live playgrounds can connect to HTTPS servers and to HTTP servers on `localhost` or `127.0.0.1`. Use HTTPS for remote servers. The docs allow inline styles for the UI and diagrams. Only development builds allow script evaluation for Next.js debugging.

## Layout

| Path | What lives there |
| --- | --- |
| `content/docs/` | Pages (`.mdx`). Each folder's `meta.json` sets nav order; `"root": true` folders become top-level tabs. |
| `app/` | Routes: home page, docs, search API, `llms.txt`, per-page Markdown (`/docs/<page>.md`) and OG images. |
| `components/mdx.tsx` | Components available in every MDX file without imports. Keep it in sync with the allow-list in `scripts/check-mdx.mjs`. |
| `components/playground/` | Interactive widgets (API console, chat, builders, simulators). |
| `lib/api-catalog.ts` | Every REST endpoint with example requests and responses. It powers `<ApiPlayground />` and the API Explorer. |
| `lib/playground/` | Browser ports of Go logic (cron parser, gateway routing) and the SDK code generator. |

## Writing pages

- Frontmatter needs `title` and `description`. `icon` takes any lucide icon name.
- Don't add imports. Use the registered components: `Callout`, `Cards`/`Card`, `Tabs`/`Tab`, `Steps`/`Step`, `TypeTable`, `Mermaid`, `ApiPlayground endpoint="ai.generate"`, and the other playground widgets.
- Keep examples true to the code. When you change a handler's JSON shape, update `lib/api-catalog.ts`.

## exFAT and network drives

macOS writes `._*` AppleDouble files on non-APFS volumes. `predev`/`prebuild` delete them, and the content collections ignore them. The logo images skip Next's image optimizer because its on-disk cache can serve a `._` file instead of the image.
