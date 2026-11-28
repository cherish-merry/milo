import { expect, test } from '@playwright/test'

// 本机运行时都没就绪、只连了 Milo Cloud（Windows 实机）：目录读失败或还在读时，菜单不能空成「还没有可用的运行时」。
// Milo Cloud 入口保留，那一层显示报错和刷新，按钮标出暂时不可用；刷新读到目录后就能换模型。
const missing = (id: string, name: string) => ({ id, name, installed: false, available: false, task_capable: false, reason: 'not_installed', auth: 'unknown', install: 'auto' })
const catalog = { configured: true, account: 'a', default_model: 'service:claude-haiku-5-5', models: [
  { value: 'service:claude-haiku-5-5', id: 'claude-haiku-5-5', display_name: 'Claude Haiku 5.5' },
  { value: 'service:claude-sonnet-5-5', id: 'claude-sonnet-5-5', display_name: 'Claude Sonnet 5.5' },
] }

for (const width of [1440, 390]) test(`只有 Milo Cloud 时目录读失败仍可重试和换模型 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => {
    localStorage.setItem('milo.locale', 'zh-CN')
    localStorage.setItem('milo.task.draft.runtime', 'remote')
    localStorage.setItem('milo.task.draft.model.remote', 'service:claude-haiku-5-5')
  })
  let fail = true, hang = false, release = () => {}
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [missing('claude-code', 'Claude Code'), missing('codex', 'Codex')] } })
    if (path === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T08:12:00Z', runtime: 'remote' } })
    if (path === '/api/inference') return route.fulfill({ json: { available: true, connected: true, has_token: true } })
    if (path === '/api/inference/models') {
      if (hang) return new Promise<void>(resolve => { release = () => { void route.fulfill({ json: catalog }).then(resolve) } })
      return fail ? route.fulfill({ status: 502, json: { error: '暂时连不上 Milo Cloud，请检查网络后重试' } }) : route.fulfill({ json: catalog })
    }
    if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [] } })
    if (path === '/api/tasks') return route.fulfill({ json: [] })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const trigger = page.getByRole('button', { name: /选择模型/ })
  await expect(trigger).toContainText('Milo Cloud · 暂时不可用')
  await trigger.click()
  const menu = page.locator('.model-catalog')
  await expect(menu.getByRole('button', { name: 'Milo Cloud', exact: true })).toBeVisible()
  await expect(menu.getByRole('alert')).toContainText('暂时连不上 Milo Cloud')
  await expect(menu).not.toContainText('还没有可用的运行时')
  await page.screenshot({ path: info.outputPath(`error-${width}.png`) })

  // 刷新时显示正在读取；读到目录后列出模型，可以换。
  hang = true
  await menu.getByRole('button', { name: '刷新 Milo Cloud 模型' }).click()
  await expect(menu.getByRole('status')).toContainText('正在读取 Milo Cloud 的模型')
  await expect(menu).not.toContainText('还没有可用的运行时')
  await page.screenshot({ path: info.outputPath(`loading-${width}.png`) })
  hang = false; fail = false
  release()
  await menu.getByRole('button', { name: 'Claude Sonnet 5.5', exact: true }).click()
  await expect(trigger).toContainText('Claude Sonnet 5.5')
  await expect(trigger).not.toContainText('暂时不可用')
  await page.screenshot({ path: info.outputPath(`ok-${width}.png`) })
})
