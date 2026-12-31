import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// The browser only talks to this origin. Dev and preview servers forward the
// API routes of the FastAPI service (ch57 API on host port 19057).
const apiTarget = process.env.API_PROXY_TARGET ?? 'http://localhost:19057';

const apiRoutes = ['/v1', '/health', '/openapi.json', '/docs'];

const proxy = Object.fromEntries(
  apiRoutes.map((route) => [route, { target: apiTarget, changeOrigin: true, ws: false }]),
);

export default defineConfig({
  plugins: [react()],
  server: { port: 18057, proxy },
  preview: { port: 18057, proxy },
  test: {
    environment: 'jsdom',
    setupFiles: ['src/test/setup.ts'],
    include: ['src/**/*.test.ts', 'src/**/*.test.tsx'],
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/**/*.test.{ts,tsx}', 'src/test/**', 'src/main.tsx', 'src/api/types.ts'],
      reporter: ['text', 'text-summary'],
      thresholds: { lines: 85, statements: 85, functions: 85, branches: 75 },
    },
  },
});
