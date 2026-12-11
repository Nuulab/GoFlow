import { defineConfig } from 'tsup';

export default defineConfig({
  entry: ['src/index.ts', 'src/ui.ts', 'src/harness-rpc.ts'],
  format: ['cjs', 'esm'],
  dts: true,
  // Share one copy of the UI classes between the `.` and `/ui` entries (ESM and CJS),
  // so `instanceof ChatSession` works no matter which entry created the instance.
  splitting: true,
  sourcemap: true,
  clean: true,
  minify: false,
  treeshake: true,
  outDir: 'dist',
  target: 'es2020',
  outExtension({ format }) {
    return {
      js: format === 'cjs' ? '.js' : '.mjs',
    };
  },
});
