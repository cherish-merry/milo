// 统一启动浏览器：优先用本机 Chrome（和项目 e2e 一致），没有再用 Playwright 自带的 Chromium。
import { createRequire } from 'node:module'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
const here = path.dirname(fileURLToPath(import.meta.url))
const require = createRequire(path.join(here, '..', '..', '..', '..', 'web', 'package.json'))
export const { chromium } = require('playwright')
export async function launch(options = {}) {
  try { return await chromium.launch({ channel: 'chrome', ...options }) } catch { return chromium.launch(options) }
}
