import { expect, test, type Page } from '@playwright/test'

// 设置 → 用量：登录用户在推理服务上的用量（调度服务记账，本机后端代为读取）。
// 没连接时引导去连接；连接后显示汇总、每日柱状图（悬停看明细，可切到表格）和按模型的表格，金额只在配置了单价时显示。
const zero = { turns: 0, requests: 0, input_tokens: 0, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, cost: 0 }
function report(days: number) {
  const list = Array.from({ length: days }, (_, i) => {
    const date = new Date(Date.UTC(2026, 10, 4 - (days - 1 - i))).toISOString().slice(0, 10)
    return i === days - 1 ? { date, turns: 3, requests: 9, input_tokens: 12000, output_tokens: 3400, cache_read_input_tokens: 80000, cache_creation_input_tokens: 2000, cost: 0.1234 }
      : i === days - 3 ? { date, turns: 1, requests: 2, input_tokens: 500, output_tokens: 100, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, cost: 0 }
      : { date, ...zero }
  })
  return {
    user: 'alice', from: list[0].date, to: list[days - 1].date, timezone: 'Asia/Shanghai', currency: 'USD', priced: true, unpriced_models: ['nova'],
    total: { turns: 4, requests: 11, input_tokens: 12500, output_tokens: 3500, cache_read_input_tokens: 80000, cache_creation_input_tokens: 2000, cost: 0.1234 },
    days: list,
    models: [{ model: 'gpt-6-astra', turns: 3, requests: 9, input_tokens: 12000, output_tokens: 3400, cache_read_input_tokens: 80000, cache_creation_input_tokens: 2000, cost: 0.1234 }, { model: 'nova', turns: 1, requests: 2, input_tokens: 500, output_tokens: 100, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, cost: 0 }],
  }
}

async function openUsage(page: Page, width: number, configured: boolean) {
  const queries: string[] = []
  let failNext = false
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (url.pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (url.pathname === '/api/inference/usage') {
      queries.push(url.search)
      if (failNext) { failNext = false; return route.fulfill({ status: 502, json: { error: '连不上 Milo Cloud，请检查服务地址和网络' } }) }
      return route.fulfill({ json: configured ? { configured: true, account: 'alice@example.com', usage: report(Number(url.searchParams.get('days'))) } : { configured: false } })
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
  return { queries, failOnce: () => { failNext = true } }
}

for (const width of [1280, 390]) {
  test(`用量页显示 Milo Cloud 的用量 ${width}`, async ({ page }) => {
    const { queries, failOnce } = await openUsage(page, width, true)
    await expect(page.getByRole('heading', { name: '用量', level: 1 })).toBeVisible()
    await expect(page.getByText('账号 alice@example.com')).toBeVisible()
    // 汇总：Token 总量（输入、输出和缓存）、轮次和调用次数、估算金额。
    await expect(page.locator('.usage-tile').filter({ hasText: 'Token' }).locator('b')).toHaveText('9.8万')
    await expect(page.locator('.usage-tile').filter({ hasText: '轮次' })).toContainText('调用模型 11 次')
    await expect(page.locator('.usage-tile').filter({ hasText: '估算金额' }).locator('b')).toHaveText('US$0.1234')
    // 有模型没有单价：金额里不含它，表格和脚注都说明。
    await expect(page.getByRole('row', { name: /nova/ })).toContainText('无单价')
    await expect(page.locator('.usage-footnote')).toContainText('没有单价、未计入金额的模型：nova')
    expect(queries[0]).toBe('?days=30')

    // 悬停最后一天看明细；方向键换到前一天。
    await page.locator('.usage-bar').last().hover()
    const tooltip = page.locator('.usage-tooltip')
    await expect(tooltip).toContainText('97,400 Token · 3 轮')
    await expect(tooltip).toContainText('缓存读取 80,000 · 缓存写入 2,000')
    await page.locator('.usage-chart-plot').focus()
    await page.keyboard.press('ArrowLeft')
    await page.keyboard.press('ArrowLeft')
    await expect(tooltip).toContainText('600 Token · 1 轮')

    // 表格视图只列有用量的天，最近的在前。
    await page.getByRole('radio', { name: '表格' }).click()
    const rows = page.locator('.usage-section').first().locator('tbody tr')
    await expect(rows).toHaveCount(2)
    await expect(rows.first()).toContainText('11月4日')

    // 换范围按服务端的“今天”取最近 N 天。
    await page.getByRole('radio', { name: '7 天' }).click()
    await expect.poll(() => queries.at(-1)).toBe('?days=7')
    await expect(page.getByRole('radio', { name: '7 天' })).toHaveAttribute('aria-checked', 'true')

    // 读取失败时说明原因，可以重试。
    failOnce()
    await page.getByRole('radio', { name: '90 天' }).click()
    await expect(page.getByRole('alert')).toContainText('连不上 Milo Cloud')
    await page.getByRole('button', { name: '重试' }).click()
    await expect(page.getByRole('alert')).toHaveCount(0)
    await expect(page.locator('.usage-tile').first()).toBeVisible()

    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
    expect(overflow).toBeLessThanOrEqual(0)
  })
}

test('没连接 Milo Cloud 时引导去连接', async ({ page }) => {
  await openUsage(page, 1280, false)
  await expect(page.getByText('还没有连接 Milo Cloud')).toBeVisible()
  await page.getByRole('button', { name: '去连接' }).click()
  await expect(page.getByRole('heading', { name: '通用', level: 1 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Milo Cloud' })).toBeVisible()
})
