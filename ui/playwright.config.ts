import { existsSync } from 'node:fs';
import { defineConfig, devices } from '@playwright/test';

const PORT = 18057;
const BASE_URL = `http://127.0.0.1:${PORT}`;

// Prefer an installed Google Chrome (channel 'chrome'). Otherwise Playwright's bundled
// Chromium is used, which needs `npx playwright install chromium` once.
const SYSTEM_CHROME = [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/google-chrome-stable',
].some((path) => existsSync(path));

export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: [['list']],
  use: {
    baseURL: BASE_URL,
    trace: 'retain-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: {
        ...devices['Desktop Chrome'],
        ...(SYSTEM_CHROME ? { channel: 'chrome' as const } : {}),
      },
    },
  ],
  // The Vite dev server only serves the UI. Every /v1 call is intercepted in the tests,
  // so no API process is started.
  webServer: {
    command: `npx vite --host 127.0.0.1 --port ${PORT} --strictPort`,
    url: BASE_URL,
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
});
