// 流式上屏探针：Chrome 经 vite 代理打开 Milo，发一条消息让 stub 运行器逐段输出同一条消息，
// 记录每个 MARK<毫秒> 第一次出现在页面上的延迟，以及流式期间页面文字增长的次数（越多越接近逐字显示）。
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
  window.__marks = []; window.__updates = []
  const seen = new Set()
  const scan = () => {
    const text = document.body ? document.body.innerText : ''
    let fresh = 0
    for (const m of text.matchAll(/MARK(\d{13})/g)) if (!seen.has(m[1]) && Number(m[1]) >= (window.__since || Infinity)) { seen.add(m[1]); fresh++; window.__marks.push(Date.now() - Number(m[1])) }
    if (fresh) window.__updates.push(Date.now())
  }
  new MutationObserver(scan).observe(document, { subtree: true, childList: true, characterData: true })
}, taskId)
const page = await context.newPage()
await page.goto(ui)
await sleep(3000)
await page.evaluate(() => { window.__since = Date.now() })
const started = await fetch(`${api}/api/tasks/${taskId}/messages`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'Sec-Fetch-Site': 'same-origin', 'X-Milo-Workspace': '1' }, body: JSON.stringify({ message: 'stream please again' }) })
if (!started.ok) throw new Error('start failed ' + started.status)
for (let i = 0; i < 120; i++) {
  await sleep(250)
  const snap = await (await fetch(`${api}/api/tasks/${taskId}`, { headers: { 'Sec-Fetch-Site': 'same-origin' } })).json()
  if (!snap.active) break
}
await sleep(800)
const marks = (await page.evaluate(() => window.__marks)).sort((a, b) => a - b)
const updates = await page.evaluate(() => window.__updates)
const q = p => marks.length ? marks[Math.min(marks.length - 1, Math.floor(p * (marks.length - 1)))] : null
const span = updates.length > 1 ? (updates.at(-1) - updates[0]) / 1000 : 0
await browser.close()
console.log(JSON.stringify({ browser_lag_ms_p50: q(0.5), browser_lag_ms_p95: q(0.95), browser_lag_ms_max: marks.at(-1) ?? null, browser_marks: marks.length, browser_updates: updates.length, browser_updates_per_s: span ? Math.round(updates.length / span * 10) / 10 : null }))
