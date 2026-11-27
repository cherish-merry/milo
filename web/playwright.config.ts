import { defineConfig } from '@playwright/test'

const port = process.env.PLAYWRIGHT_PORT || '1420'
const url = `http://127.0.0.1:${port}`
export default defineConfig({
  testDir: './e2e',
  testMatch: '**/*.pw.ts',
  use: { baseURL: url, channel: 'chrome', locale: 'zh-CN', screenshot: 'only-on-failure' },
  webServer: { command: `npm run dev -- --host 127.0.0.1 --port ${port}`, url, reuseExistingServer: false },
})
