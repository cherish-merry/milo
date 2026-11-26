import { expect, test, type Page } from '@playwright/test'

// 设置 → 用量顶部的余额与充值：推理服务开启计费时显示余额、充值金额和最近流水；
// 点充值由本机后端下单，拿到收银台链接后打开，等待付款期间刷新余额，到账后提示消失。
const shots = process.env.BILLING_SHOTS || ''
const zero = { turns: 0, requests: 0, input_tokens: 0, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, cost: 0 }
const usage = { user: 'alice', from: '2026-11-18', to: '2026-11-24', timezone: 'UTC', currency: 'USD', priced: true, total: zero, days: Array.from({ length: 7 }, (_, i) => ({ date: `2026-11-${18 + i}`, ...zero })), models: [] }

function billing(balance: number, entries = true) {
  return {
    enabled: true, currency: 'USD', balance: (balance / 1e6).toFixed(2), balance_micros: balance, topup: true, presets: ['10', '20', '50', '100'], min_topup: '5', max_topup: '1000',
    entries: entries ? [
      { id: 3, kind: 'usage', micros: -1590, balance_after_micros: balance, note: 'gpt-6-astra · 输入 280 · 输出 50', created: '2026-11-24T08:30:00Z' },
      { id: 2, kind: 'topup', micros: 20_000_000, balance_after_micros: balance + 1590, note: '充值 20.00 USD', created: '2026-11-24T08:00:00Z' },
    ] : [],
    orders: [],
  }
}

async function open(page: Page, width: number, state: { balance: number }) {
  const posted: string[] = []
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); window.open = () => null })
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (url.pathname === '/api/inference/usage') return route.fulfill({ json: { configured: true, account: 'alice@example.com', usage } })
    if (url.pathname === '/api/inference/billing') return route.fulfill({ json: { configured: true, billing: billing(state.balance, state.balance > 0) } })
    if (url.pathname === '/api/inference/billing/topup') {
      posted.push(route.request().postData() || '')
      return route.fulfill({ json: { order_id: 'topup_1', checkout_url: 'https://pancake.waffo.ai/store/milo/checkout/cs_1', amount: '50.00', currency: 'USD' } })
    }
    if (url.pathname === '/api/inference') return route.fulfill({ json: { url: '', has_token: false, managed: false } })
    if (url.pathname === '/api/inference/models') return route.fulfill({ json: { configured: false, models: [] } })
    if (url.pathname === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
    if (url.pathname === '/api/account') return route.fulfill({ json: { required: false, signed_in: false } })
    if (url.pathname === '/api/milohub/settings') return route.fulfill({ json: { url: '' } })
    return route.fulfill({ json: [] })
  })
  await page.goto('/')
  if (width < 800) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
  await page.getByRole('button', { name: '设置', exact: true }).click()
  await page.getByRole('button', { name: '用量', exact: true }).click()
  return posted
}

for (const width of [1280, 390]) {
  test(`余额为零时提示充值，充值后到账 ${width}`, async ({ page }) => {
    const state = { balance: 0 }
    const posted = await open(page, width, state)
    const panel = page.locator('.billing-panel')
    await expect(panel.getByText('余额不足，Milo Cloud 已暂停')).toBeVisible()
    await expect(panel.locator('.billing-balance b')).toHaveText('US$0.00')
    if (shots) await page.screenshot({ path: `${shots}/billing-empty-${width}.png`, fullPage: true })
    await panel.getByRole('radio', { name: 'US$50.00' }).click()
    await panel.getByRole('button', { name: '充值 US$50.00' }).click()
    await expect(panel.getByRole('status')).toContainText('已在浏览器打开收银台')
    expect(JSON.parse(posted[0])).toEqual({ amount: '50' })
    // Waffo 回调到账后，轮询读到更高的余额，等待提示消失。
    state.balance = 48_498_410
    await expect(panel.locator('.billing-balance b')).toHaveText('US$48.50', { timeout: 15000 })
    await expect(panel.getByRole('status')).toHaveCount(0)
    await expect(panel.getByRole('row', { name: /充值 20.00 USD/ })).toContainText('+US$20.00')
    await expect(panel.getByRole('row', { name: /gpt-6-astra/ })).toContainText('-US$0.0016')
    if (shots) await page.screenshot({ path: `${shots}/billing-funded-${width}.png`, fullPage: true })
  })
}
