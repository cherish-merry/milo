// 浏览器驱动：模拟用户只通过它看界面、操作界面，不依赖被测应用的接口和数据格式。
// 标准输入每行一条 JSON 命令，标准输出每行一条 JSON 结果：
//   {"cmd":"goto","url":...}
//   {"cmd":"snapshot","png":"/path.png"}            -> {aria, text, url}
//   {"cmd":"click","role":"button","name":"发送","nth":0} 或 {"cmd":"click","text":"确认并开始"}
//   {"cmd":"type","role":"textbox","name":"...","text":"...","submit":true}
//   {"cmd":"press","key":"Enter"}
//   {"cmd":"close"}
import readline from 'node:readline'
import { launch } from './browser.mjs'

const browser = await launch()
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'zh-CN' })
const page = await context.newPage()
page.setDefaultTimeout(8000)

function target(c) {
  let loc
  if (c.css) loc = page.locator(c.css)
  else if (c.role) loc = page.getByRole(c.role, c.name ? { name: c.name, exact: !!c.exact } : {})
  else if (c.label) loc = page.getByLabel(c.label)
  else if (c.placeholder) loc = page.getByPlaceholder(c.placeholder)
  else loc = page.getByText(c.text, { exact: !!c.exact })
  return c.nth === -1 ? loc.last() : loc.nth(c.nth || 0)
}

async function handle(c) {
  switch (c.cmd) {
    case 'goto': await page.goto(c.url, { waitUntil: 'load', timeout: 30000 }); return {}
    case 'snapshot': {
      const aria = await page.locator('body').ariaSnapshot({ timeout: 15000 }).catch(e => `(aria snapshot failed: ${e.message})`)
      const text = await page.locator('body').innerText({ timeout: 15000 }).catch(() => '')
      if (c.png) await page.screenshot({ path: c.png }).catch(() => {})
      return { aria, text, url: page.url() }
    }
    case 'click': await target(c).click(); return {}
    case 'hover': await target(c).hover(); return {}
    case 'type': {
      const loc = target(c)
      await loc.click()
      await loc.fill(c.text)
      if (c.submit) await loc.press('Enter')
      return {}
    }
    case 'press': await page.keyboard.press(c.key); return {}
    case 'reload': await page.reload({ waitUntil: 'load' }); return {}
    case 'close': await browser.close(); process.exit(0)
    default: throw new Error(`unknown cmd ${c.cmd}`)
  }
}

const rl = readline.createInterface({ input: process.stdin })
for await (const line of rl) {
  if (!line.trim()) continue
  let out
  try { out = { ok: true, ...(await handle(JSON.parse(line))) } } catch (e) { out = { ok: false, error: String(e.message || e).slice(0, 600) } }
  process.stdout.write(JSON.stringify(out) + '\n')
}
await browser.close()
