import { expect, test, type Page } from '@playwright/test'

// 设置 → 通用 → 版本更新：只在桌面客户端里出现，通过外壳的 app_update_check / app_update_install 命令检查和安装。
type Shell = { enabled: boolean; available: boolean; installs?: number }
async function openGeneral(page: Page, shell?: Shell, tasks: { status: string }[] = []) {
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  if (shell) {
    await page.addInitScript((initial: Shell) => {
      const state = { ...initial, installs: 0 }
      ;(window as unknown as Record<string, unknown>).__miloShell = state
      ;(window as unknown as Record<string, unknown>).__TAURI_INTERNALS__ = {
        invoke: async (command: string) => {
          if (command === 'app_update_check') return { enabled: state.enabled, current: '0.1.0', available: state.available, version: state.available ? '0.2.0' : null, notes: state.available ? '修复了若干问题' : null }
          if (command === 'app_update_install') { state.installs++; return null }
          throw new Error(`unknown command ${command}`)
        },
      }
    }, shell)
  }
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (url.pathname === '/api/tasks') return route.fulfill({ json: tasks.map((task, index) => ({ id: `t${index}`, goal: '整理周报', title: '整理周报', events: [], plan: [], created_at: '2026-11-24T00:00:00Z', updated_at: '2026-11-24T00:00:00Z', ...task })) })
    if (url.pathname === '/api/inference') return route.fulfill({ json: { url: '', has_token: false, managed: false } })
    if (url.pathname === '/api/inference/models') return route.fulfill({ json: { configured: false, models: [] } })
    if (url.pathname === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
    if (url.pathname === '/api/account') return route.fulfill({ json: { required: false, signed_in: false } })
    if (url.pathname === '/api/milohub/settings') return route.fulfill({ json: { url: '' } })
    return route.fulfill({ json: [] })
  })
  await page.goto('/')
  await page.getByRole('button', { name: '设置', exact: true }).click()
  return page.locator('section').filter({ has: page.getByRole('heading', { name: '版本更新', level: 2 }) })
}

test('网页版不显示版本更新', async ({ page }) => {
  await openGeneral(page)
  await expect(page.getByRole('heading', { name: '数据目录', level: 2 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'MiloHub', level: 2 })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: '版本更新', level: 2 })).toHaveCount(0)
})

test('没有开启自动更新的安装包', async ({ page }) => {
  const section = await openGeneral(page, { enabled: false, available: false })
  await expect(section).toContainText('这个安装包没有开启自动更新')
  await expect(section.getByRole('button', { name: '检查更新' })).toBeDisabled()
})

test('已是最新版本', async ({ page }) => {
  const section = await openGeneral(page, { enabled: true, available: false })
  await expect(section).toContainText('Milo 0.1.0')
  await expect(section).toContainText('已是最新版本')
  await expect(section.getByRole('button', { name: '检查更新' })).toBeEnabled()
})

test('有任务在跑时先提醒再更新', async ({ page }) => {
  const section = await openGeneral(page, { enabled: true, available: true }, [{ status: 'running' }, { status: 'completed' }])
  await expect(section).toContainText('有新版本 0.2.0')
  await expect(section).toContainText('修复了若干问题')
  await section.scrollIntoViewIfNeeded()
  await page.screenshot({ path: 'test-results/app-update-available.png' })
  await section.getByRole('button', { name: '更新并重启' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('有 1 个任务正在运行')
  await page.screenshot({ path: 'test-results/app-update-confirm.png' })
  await dialog.getByRole('button', { name: '取消' }).click()
  expect(await page.evaluate(() => (window as unknown as { __miloShell: Shell }).__miloShell.installs)).toBe(0)
  await section.getByRole('button', { name: '更新并重启' }).click()
  await page.getByRole('dialog').getByRole('button', { name: /确定|确认|继续/ }).click()
  await expect(section).toContainText('正在下载并安装')
  expect(await page.evaluate(() => (window as unknown as { __miloShell: Shell }).__miloShell.installs)).toBe(1)
})
