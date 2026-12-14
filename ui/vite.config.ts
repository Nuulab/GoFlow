/// <reference types="vitest/config" />
import { existsSync, readdirSync, rmSync } from 'node:fs';
import path from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';
import { consoleMockPlugin } from './mock/plugin';

const outDir = path.resolve(__dirname, '../pkg/console/dist');

/** Removes macOS AppleDouble files ("._name") that exFAT volumes collect, so they never reach the embedded dist. */
function noAppleDouble(): Plugin {
  const clean = (dir: string) => {
    if (!existsSync(dir)) return;
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, e.name);
      if (e.name.startsWith('._')) rmSync(full, { force: true, recursive: true });
      else if (e.isDirectory()) clean(full);
    }
  };
  return {
    name: 'goflow-no-appledouble',
    apply: 'build',
    closeBundle() {
      clean(outDir);
    },
  };
}

// Dev mocks are opt-in (`npm run dev:mock`), never part of a build.
const useMocks = process.env.VITE_CONSOLE_MOCKS === '1';
const target = process.env.GOFLOW_URL ?? 'http://localhost:8080';

export default defineConfig({
  base: '/console/',
  plugins: [react(), tailwindcss(), noAppleDouble(), ...(useMocks ? [consoleMockPlugin()] : [])],
  resolve: {
    dedupe: ['react','react-dom'],
    alias: {
      '@': path.resolve(__dirname, './src'),
      '@nuulab/goflow': path.resolve(__dirname, '../sdk/js/src/index.ts'),
    },
  },
  build: {
    outDir,
    emptyOutDir: true,
    sourcemap: false,
    chunkSizeWarningLimit: 900,
    rollupOptions: {
      output: {
        manualChunks: {
          react: ['react', 'react-dom', 'react-router'],
          radix: ['radix-ui', 'cmdk'],
        },
      },
    },
  },
  server: {
    port: 5173,
    open: '/console/',
    watch: { ignored: ['**/._*'] },
    proxy: useMocks
      ? undefined
      : {
          '/api': { target, changeOrigin: true },
          '/console/api': { target, changeOrigin: true },
          '/health': { target, changeOrigin: true },
          '/ws': { target: target.replace(/^http/, 'ws'), ws: true },
        },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    exclude: ['**/node_modules/**', '**/._*'],
    css: false,
  },
});
