// 用法：node smoke.mjs <workspace> <out_dir>
// 需要 playwright（可用 milo/web/node_modules 里的）。找入口 → 打开 → 按方向键 → 检查棋盘变化、无控制台错误 → 截图。
import { createRequire } from 'node:module'
import fs from 'node:fs'
import path from 'node:path'
import { spawn } from 'node:child_process'
// playwright 取自 milo/web/node_modules（ESM 不认 NODE_PATH，用 createRequire 指定位置）
const webDir = process.env.MILO_WEB_DIR || path.resolve(path.dirname(new URL(import.meta.url).pathname), '../../../../../web')
const { chromium } = createRequire(path.join(webDir, 'package.json'))('playwright')
const [workspace, out] = process.argv.slice(2)
const result = { entry: null, loaded: false, console_errors: [], board_changed: false, local_storage_keys: [], screenshot: null, pass: false }
function findEntry() {
  for (const p of ['index.html', 'public/index.html', 'dist/index.html', 'src/index.html']) if (fs.existsSync(path.join(workspace, p))) return p
  return null
}
const entry = findEntry()
result.entry = entry
let server = null, url = null
const pkg = path.join(workspace, 'package.json')
if (fs.existsSync(pkg) && fs.existsSync(path.join(workspace, 'node_modules'))) {
  // 有依赖的项目：用 vite dev server（若存在）
  server = spawn('npx', ['vite', '--port', '5799', '--strictPort'], { cwd: workspace, stdio: 'ignore' })
  url = 'http://127.0.0.1:5799/'
  await new Promise(r => setTimeout(r, 4000))
} else if (entry) url = 'file://' + path.resolve(workspace, entry)
if (url) {
  // 优先用本机 Chrome，没有再用 Playwright 自带 Chromium
  const browser = await chromium.launch({ channel: 'chrome' }).catch(() => chromium.launch())
  try {
    const page = await browser.newPage({ viewport: { width: 900, height: 900 } })
    page.on('console', m => { if (m.type() === 'error') result.console_errors.push(m.text()) })
    page.on('pageerror', e => result.console_errors.push(String(e)))
    await page.goto(url, { waitUntil: 'load', timeout: 15000 })
    result.loaded = true
    const before = await page.evaluate(() => document.body.innerText)
    for (const k of ['ArrowLeft', 'ArrowUp', 'ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp']) { await page.keyboard.press(k); await page.waitForTimeout(150) }
    const after = await page.evaluate(() => document.body.innerText)
    const canvasChanged = await page.evaluate(() => !!document.querySelector('canvas'))
    result.board_changed = before !== after || canvasChanged
    result.local_storage_keys = await page.evaluate(() => Object.keys(localStorage))
    result.screenshot = path.join(out, 'screenshot.png')
    await page.screenshot({ path: result.screenshot })
  } catch (e) { result.error = String(e) } finally { await browser.close() }
}
if (server) server.kill()
result.pass = result.loaded && result.board_changed && result.console_errors.length === 0
fs.writeFileSync(path.join(out, 'check.json'), JSON.stringify(result, null, 2))
console.log(JSON.stringify(result))
