# GoFlow docs

The documentation site for GoFlow: Next.js 16, Fumadocs 16 and Tailwind CSS 4.

```bash
npm install
npm run dev        # http://localhost:3000
npm run build      # production build (static pages, OG images, llms.txt)
npm run check      # validate MDX, components, frontmatter and /docs links
npm run typecheck  # Next route types + tsc
```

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
