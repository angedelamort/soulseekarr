import { defineConfig, devices } from '@playwright/test'

export default defineConfig({
  testDir: './tests',
  timeout: 30_000,
  workers: 1,
  use: { baseURL: process.env.SOULSEEKARR_TEST_URL, trace: 'retain-on-failure' },
  projects: [
    { name: 'Desktop', use: { ...devices['Desktop Chrome'] } },
    { name: 'Mobile', use: { ...devices['Pixel 5'], viewport: { width: 360, height: 760 } } },
  ],
})
