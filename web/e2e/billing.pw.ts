import { expect, test, type Page } from '@playwright/test'

// 设置 → 订阅与用量顶部：两张套餐卡片（月度订阅 / 单次购买）各自有价格、说明和按钮；
// 点哪张就按哪个套餐下单并打开收银台；按月续费中时不再显示套餐，只留「管理订阅」。
const shots = process.env.BILLING_SHOTS || ''
const zero = { turns: 0, requests: 0, input_tokens: 0, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, cost: 0 }
const usage = { user: 'alice', from: '2026-11-18', to: '2026-11-24', timezone: 'UTC', currency: 'USD', priced: true, total: zero, days: Array.from({ length: 7 }, (_, i) => ({ date: `2026-11-${18 + i}`, ...zero })), models: [] }
const plans = [{ id: 'monthly', name: '月度订阅', price: '9.90', days: 30 }, { id: 'once30', name: '单次购买', price: '9.90', days: 30, once: true }]
type State = 'none' | 'canceling' | 'active'

function billing(state: State) {
  const paid = state !== 'none'
  return {
    enabled: true, active: paid, plan: paid ? 'monthly' : undefined, expires: paid ? '2026-12-28T00:00:00Z' : undefined, currency: 'USD', checkout: true, plans,
    renewal: state === 'none' ? undefined : state, manage_url: paid ? 'https://pancake.waffo.ai/consumer/portal/login' : undefined,
    entries: paid ? [{ id: 1, kind: 'purchase', days: 30, expires_after: '2026-12-28T00:00:00Z', note: '月度订阅', created: '2026-11-28T08:00:00Z' }] : [], orders: [],
  }
}

async function open(page: Page, width: number, state: State) {
  const posted: string[] = []
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); window.open = () => null })
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (url.pathname === '/api/inference/usage') return route.fulfill({ json: { configured: true, account: 'alice@example.com', usage } })
    if (url.pathname === '/api/inference/billing') return route.fulfill({ json: { configured: true, billing: billing(state) } })
    if (url.pathname === '/api/inference/billing/subscribe') {
      posted.push(route.request().postData() || '')
      return route.fulfill({ json: { order_id: 'ord_1', checkout_url: 'https://pancake.waffo.ai/store/milo/checkout/cs_1' } })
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
  await page.getByRole('button', { name: /用量/ }).first().click()
  await expect(page.locator('.billing-panel')).toBeVisible()
  return posted
}

for (const width of [1280, 390]) {
  test(`未订阅：两张套餐卡片各自下单 ${width}`, async ({ page }) => {
    const posted = await open(page, width, 'none')
    const panel = page.locator('.billing-panel')
    await expect(panel.locator('.billing-option')).toHaveCount(2)
    await expect(panel.getByText('重新开启订阅')).toHaveCount(0)
    if (shots) await panel.screenshot({ path: `${shots}/billing-none-${width}.png` })
    await panel.getByRole('button', { name: '购买 30 天 US$9.90' }).click()
    await expect.poll(() => posted.length).toBe(1)
    expect(JSON.parse(posted[0])).toEqual({ plan: 'once30' })
  })
}

test('已取消续费：仍可选两种套餐，不出现「重新开启订阅」', async ({ page }) => {
  const posted = await open(page, 1280, 'canceling')
  const panel = page.locator('.billing-panel')
  await expect(panel.locator('.billing-option')).toHaveCount(2)
  await expect(panel.getByText('重新开启订阅')).toHaveCount(0)
  if (shots) await panel.screenshot({ path: `${shots}/billing-canceling-1280.png` })
  await panel.getByRole('button', { name: '订阅 US$9.90' }).click()
  await expect.poll(() => posted.length).toBe(1)
  expect(JSON.parse(posted[0])).toEqual({ plan: 'monthly' })
})

test('按月续费中：不显示套餐，只有管理订阅', async ({ page }) => {
  await open(page, 1280, 'active')
  const panel = page.locator('.billing-panel')
  await expect(panel.locator('.billing-option')).toHaveCount(0)
  await expect(panel.getByRole('button', { name: /管理订阅/ })).toBeVisible()
  if (shots) await panel.screenshot({ path: `${shots}/billing-active-1280.png` })
})
