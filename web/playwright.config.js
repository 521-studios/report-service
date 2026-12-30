import { defineConfig, devices } from '@playwright/test'

const PORT = 5191 // not the demo's own, so a demo left running isn't what gets tested
const phone = { ...devices['iPhone 14'], viewport: { width: 390, height: 844 } }
// WebKit is the closest thing to an iPhone here. CI runs it; it needs system packages ares hasn't got.
const webkit = process.env.CI ? [
  { name: 'webkit', use: { ...devices['Desktop Safari'] }, grepInvert: /@touch/ },
  { name: 'webkit-phone', use: phone, grepInvert: /@touch/ },
] : []

export default defineConfig({
  testDir: 'test',
  workers: 2,
  fullyParallel: true,
  timeout: 20_000,
  forbidOnly: !!process.env.CI,
  use: { baseURL: `http://127.0.0.1:${PORT}`, screenshot: 'only-on-failure' },
  webServer: { command: 'node web/build.mjs --serve', cwd: '..', env: { PORT: String(PORT) }, url: `http://127.0.0.1:${PORT}` },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } },
    { name: 'chromium-phone', use: { ...phone, defaultBrowserType: 'chromium' } },
    ...webkit,
  ],
})
