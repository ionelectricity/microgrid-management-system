import { defineConfig } from '@playwright/test'

// End-to-end tests against the real backend (backend/, Go) serving the
// built app. Run `pnpm build` first; `pnpm test:e2e` does both.
export default defineConfig({
  testDir: 'e2e',
  timeout: 60 * 1000,
  retries: 0,
  workers: 1,
  reporter: process.env.CI ? 'github' : 'list',
  use: {
    baseURL: 'https://127.0.0.1:18443',
    ignoreHTTPSErrors: true,
    trace: 'retain-on-failure',
  },
  webServer: {
    command: 'sh e2e/start-backend.sh',
    url: 'https://127.0.0.1:18443/health',
    ignoreHTTPSErrors: true,
    reuseExistingServer: false,
    timeout: 180 * 1000,
  },
})
