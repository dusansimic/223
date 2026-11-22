import { defineConfig, devices } from '@playwright/test'

const DB = 'postgres://wasched:wasched@localhost:55432/wasched?sslmode=disable'
const CI = !!process.env.CI

export default defineConfig({
  testDir: './e2e',
  testMatch: '**/*.spec.ts',
  fullyParallel: false,
  workers: 2,
  retries: 0,
  timeout: 240_000,
  expect: { timeout: 10_000 },
  reporter: [['list']],
  globalSetup: './e2e/global-setup.ts',
  globalTeardown: './e2e/global-teardown.ts',
  use: {
    baseURL: 'http://localhost:5173',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    timezoneId: 'Europe/Belgrade',
    locale: 'en-GB',
    ...devices['Desktop Chrome'],
  },
  projects: [{ name: 'chromium' }],
  webServer: [
    {
      command: 'go run ./cmd/wasched serve',
      cwd: '../backend',
      url: 'http://localhost:18080/healthz',
      reuseExistingServer: !CI,
      timeout: 180_000,
      stdout: 'pipe',
      env: {
        DATABASE_URL: process.env.DATABASE_URL ?? DB,
        LISTEN_ADDR: ':18080',
        METRICS_ADDR: ':19090',
        COOKIE_SECURE: 'false',
        LOG_FORMAT: 'text',
        PUBLIC_ORIGIN: 'http://localhost:5173',
        WASCHED_FAKE_SEND: 'true',
      },
    },
    {
      command: 'pnpm dev --port 5173 --strictPort',
      url: 'http://localhost:5173',
      reuseExistingServer: !CI,
      timeout: 60_000,
    },
  ],
})
