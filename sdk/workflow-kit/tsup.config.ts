import { readFile } from 'node:fs/promises';
import { defineConfig } from 'tsup';

/** Minifies the component stylesheet (a template literal in src/ui/styles.ts) at build time. */
const minifyCss = {
  name: 'minify-css',
  setup(build: any) {
    build.onLoad({ filter: /ui[\\/]styles\.ts$/ }, async (args: { path: string }) => {
      const src = await readFile(args.path, 'utf8');
      const contents = src.replace(/css = \/\* css \*\/ `([\s\S]*?)`;/, (_m, body: string) => {
        const min = body
          .replace(/\/\*[\s\S]*?\*\//g, '')
          .replace(/\s+/g, ' ')
          .replace(/\s*([{};,>])\s*/g, '$1')
          .replace(/:\s+/g, ':')
          .replace(/;}/g, '}')
          .trim();
        return `css = \`${min}\`;`;
      });
      return { contents, loader: 'ts' };
    });
  },
};

const common = { target: 'es2020', sourcemap: true, treeshake: true, esbuildPlugins: [minifyCss] } as const;
const jsx = (o: any) => {
  o.jsx = 'automatic';
  o.jsxImportSource = 'preact';
};

export default defineConfig([
  // Headless core and server helpers: ESM + CJS, no DOM side effects.
  { ...common, entry: { index: 'src/index.ts', server: 'src/server.ts' }, format: ['esm', 'cjs'], dts: true, clean: true, outDir: 'dist' },
  // Custom elements and React wrappers (Preact is bundled, so it never clashes with the host app's framework).
  { ...common, entry: { elements: 'src/elements.ts', react: 'src/react.ts' }, format: ['esm'], dts: true, outDir: 'dist', noExternal: ['preact'], external: ['react'], esbuildOptions: jsx },
  // One-file build for <script type="module"> and CDNs: everything, minified.
  { ...common, entry: { 'workflow-kit': 'src/standalone.ts' }, format: ['esm'], dts: false, minify: true, outDir: 'dist', noExternal: [/.*/], esbuildOptions: jsx },
]);
