// 打开一个页面（file:// 或 http://），记录控制台错误并截图：node pagecheck.mjs <url> <out.png>
import { launch } from './browser.mjs'
const [url, out] = process.argv.slice(2)
const browser = await launch()
const page = await browser.newPage({ viewport: { width: 1280, height: 860 } })
const errors = []
page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
page.on('pageerror', e => errors.push(String(e)))
let ok = true
try { await page.goto(url, { waitUntil: 'load', timeout: 15000 }); await page.waitForTimeout(800) } catch (e) { ok = false; errors.push(String(e)) }
if (out) await page.screenshot({ path: out, fullPage: false }).catch(() => {})
const text = ok ? (await page.locator('body').innerText().catch(() => '')).slice(0, 2000) : ''
console.log(JSON.stringify({ ok, errors, text }))
await browser.close()
