// 前端探针：用 Playwright + Chrome 打开 Milo，统计空闲与执行中每秒的 /api 请求数，
// 以及运行器产出一段文字到它出现在页面上的延迟（文字里带 MARK<毫秒时间戳>）。
// 用法：node frontend_probe.mjs <web 目录> <界面地址> <后端地址> <任务 ID>
import { createRequire } from 'node:module'
import path from 'node:path'

const [web, ui, api, taskId] = process.argv.slice(2)
const require = createRequire(path.join(path.resolve(web), 'package.json'))
const { chromium } = require('@playwright/test')
const sleep = ms => new Promise(r => setTimeout(r, ms))

const browser = await chromium.launch({ channel: 'chrome', headless: true })
const context = await browser.newContext()
await context.addInitScript(id => {
  localStorage.setItem('milo.task.selected', id)
  window.__marks = []
  const seen = new Set()
  const scan = () => {
    const text = document.body ? document.body.innerText : ''
    for (const m of text.matchAll(/MARK(\d{13})/g)) {
      if (!seen.has(m[1])) { seen.add(m[1]); window.__marks.push(Date.now() - Number(m[1])) }
    }
  }
  new MutationObserver(scan).observe(document, { subtree: true, childList: true, characterData: true })
}, taskId)
const page = await context.newPage()
let counting = false, requests = 0, bytes = 0
const paths = {}
page.on('request', req => {
  const url = new URL(req.url())
  if (!counting || !url.pathname.startsWith('/api/')) return
  requests++
  const key = url.pathname.replace(/[0-9a-f-]{36}/g, ':id')
  paths[key] = (paths[key] || 0) + 1
})
page.on('response', async res => {
  if (!counting || !new URL(res.url()).pathname.startsWith('/api/')) return
  const len = Number(res.headers()['content-length'] || 0)
  bytes += len
})
await page.goto(ui)
await sleep(4000)
const window_ms = 10000
counting = true; requests = 0; bytes = 0
await sleep(window_ms)
counting = false
const idle = { rps: requests / (window_ms / 1000), paths: { ...paths } }
for (const k of Object.keys(paths)) delete paths[k]
const started = await fetch(`${api}/api/tasks/${taskId}/messages`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'Sec-Fetch-Site': 'same-origin', 'X-Milo-Workspace': '1' }, body: JSON.stringify({ message: 'stream please' }) })
if (!started.ok) throw new Error('start failed ' + started.status + ' ' + await started.text())
await sleep(1000)
counting = true; requests = 0; bytes = 0
await sleep(window_ms)
counting = false
const running = { rps: requests / (window_ms / 1000), paths: { ...paths } }
const marks = (await page.evaluate(() => window.__marks)).sort((a, b) => a - b)
const q = p => marks.length ? marks[Math.min(marks.length - 1, Math.floor(p * (marks.length - 1)))] : null
await browser.close()
console.log(JSON.stringify({ frontend_idle_rps: idle.rps, frontend_running_rps: running.rps, frontend_idle_paths: idle.paths, frontend_running_paths: running.paths, frontend_mark_lag_ms_p50: q(0.5), frontend_mark_lag_ms_p95: q(0.95), frontend_marks_seen: marks.length }))
