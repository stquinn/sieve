// @ts-check
import { defineConfig, devices } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: '*.spec.js',
  outputDir: '../../tmp/e2e/results',
  globalSetup: './build.js',
  fullyParallel: true,
  workers: process.env.CI ? 2 : 4,
  retries: 0,
  forbidOnly: !!process.env.CI,
  timeout: 30_000,
  expect: { timeout: 5_000 },
  reporter: 'list',
  use: { ...devices['Desktop Safari'], viewport: { width: 1200, height: 800 }, screenshot: 'only-on-failure' },
  projects: [{ name: 'webkit' }],
})
