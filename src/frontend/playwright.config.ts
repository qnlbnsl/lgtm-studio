import { defineConfig } from '@playwright/test';

// The specs in e2e/real-server/ drive the website against the real Go server (issue 1887). They run only through
// deploy/test/browser-real-server.sh, which starts the server, a client and the website for each spec, and sets
// LGTM_REAL_SERVER_SOCKET. Every other spec runs against fixture servers and never sees them.
const realServer = process.env.LGTM_REAL_SERVER_SOCKET;

export default defineConfig({
  testDir: './e2e',
  testMatch: realServer ? 'real-server/**/*.spec.ts' : '**/*.{test,spec}.{ts,tsx}',
  testIgnore: realServer ? [] : ['real-server/**'],
  globalSetup: realServer ? './e2e/real-server/bridge.ts' : './e2e/support/repository-server.ts',
  forbidOnly: Boolean(process.env.CI),
  retries: 0,
  // Measured on 2026-11-29 on 40 processors: 2 workers took about 7 minutes, 12 took 2.0 minutes, and 24 took 1.9
  // minutes with one wall-clock case failing under the load. A real server is one state for the whole spec, so its
  // tests run one after the other.
  workers: realServer ? 1 : 12,
  // A real server waits for a client and for the stand-in of its agents.
  timeout: realServer ? 300_000 : 45_000,
  ...(realServer && { expect: { timeout: 30_000 } }),
  use: {
    browserName: 'chromium',
    headless: true,
    serviceWorkers: 'block',
    actionTimeout: realServer ? 30_000 : 6000,
    ...(realServer && { baseURL: `http://127.0.0.1:${process.env.LGTM_REAL_SERVER_PORT}` }),
  },
  projects: realServer
    ? [{ name: 'desktop', use: { viewport: { width: 1440, height: 900 } } }]
    : [
      { name: 'desktop', use: { viewport: { width: 1440, height: 900 } } },
      { name: 'phone', use: { viewport: { width: 390, height: 844 } } },
    ],
});
