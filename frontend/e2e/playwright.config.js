// @ts-check
import { defineConfig, devices } from '@playwright/test'

/** The browser draws in software with the devShell's Mesa, so a machine with no graphics runs it too. */
const drawing = { __EGL_VENDOR_LIBRARY_FILENAMES: process.env.SIEVE_E2E_EGL_VENDOR ?? '', LIBGL_ALWAYS_SOFTWARE: '1' }

export default defineConfig({
  testDir: '.',
  testMatch: '*.spec.js',
  outputDir: '../../tmp/e2e/results',
  globalSetup: './build.js',
  fullyParallel: true,
  workers: process.env.CI ? 2 : 4,
  retries: 0,
  forbidOnly: !!process.env.CI,
  timeout: process.env.CI ? 60_000 : 30_000,
  expect: { timeout: 5_000 },
  reporter: 'list',
  use: {
    ...devices['Desktop Safari'],
    viewport: { width: 1200, height: 800 },
    screenshot: 'only-on-failure',
    launchOptions: { env: { ...process.env, ...drawing } },
  },
  projects: [
    { name: 'warm-up', testMatch: 'warm-up.js' },
    { name: 'webkit', dependencies: ['warm-up'] },
  ],
})
