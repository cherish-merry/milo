// 模拟用户试用网页交付物：node trypage.mjs <url> <script.mjs> [shot_dir]
// script.mjs 导出 default async (page, shot) => any；shot(name) 截图到 shot_dir。返回值和控制台错误打印成 JSON。
import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { launch } from './browser.mjs'
const [url, script, dir = '.'] = process.argv.slice(2)
const browser = await launch()
const page = await browser.newPage({ viewport: { width: 1280, height: 860 } })
const errors = []
page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
page.on('pageerror', e => errors.push(String(e)))
const shots = []
const shot = async name => { const p = path.resolve(dir, `${name}.png`); await page.screenshot({ path: p }); shots.push(p); return p }
let result, error
try {
  await page.goto(url, { waitUntil: 'load', timeout: 20000 })
  const fn = (await import(pathToFileURL(path.resolve(script)).href)).default
  result = await fn(page, shot)
} catch (e) { error = String(e.message || e) }
console.log(JSON.stringify({ result, error, errors, shots }, null, 1))
await browser.close()
