import { expect, test, type Page } from '@playwright/test'

// 设置 → 通用 → 数据目录：任务和系统配置共用一个目录，默认 ~/.milo；换目录或恢复默认后重新打开 Milo 生效。
async function openGeneral(page: Page, width: number, options: { missing?: boolean; initial?: Record<string, unknown> } = {}) {
  const puts: { dir: string }[] = []
  const home = '/Users/me/.milo'
  let state: Record<string, unknown> = { dir: home, default_dir: home, custom: false, summary: { tasks: 3, automations: 1 }, native_picker: true, ...options.initial }
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url()), method = route.request().method()
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (url.pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (url.pathname.startsWith('/api/settings/data-dir') && options.missing) return route.fulfill({ status: 404, body: '404 page not found' })
    if (url.pathname === '/api/settings/data-dir' && method === 'GET') return route.fulfill({ json: state })
    if (url.pathname === '/api/settings/data-dir/pick') return route.fulfill({ json: { path: '/Volumes/Data/Milo' } })
    if (url.pathname === '/api/settings/data-dir' && method === 'PUT') {
      expect(route.request().headers()['x-milo-workspace']).toBe('1')
      const input = route.request().postDataJSON()
      puts.push(input)
      // 正在使用的目录不变，只记下重新打开后要用的目录。
      const next = input.dir || home
      state = { ...state, custom: !!input.dir, next: next === state.dir ? undefined : next }
      return route.fulfill({ json: state })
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
  return { puts, section: page.locator('section.task-data-settings') }
}

for (const width of [1280, 390]) {
  test(`选择数据目录 ${width}`, async ({ page }) => {
    const { puts, section } = await openGeneral(page, width)
    await expect(section.getByRole('heading', { name: '数据目录', level: 2 })).toBeVisible()
    await expect(section.locator('.task-data-path')).toHaveText('/Users/me/.milo')
    await expect(section).toContainText('默认')
    await expect(section).toContainText('3 个任务 · 1 个自动化')
    await expect(section).toContainText('以及模型、连接器、Prompt 和日志都存在这里')
    await expect(section).not.toContainText('不能更改')
    await expect(section.locator('.task-data-footnote')).toHaveCount(0)
    await section.scrollIntoViewIfNeeded()
    await page.screenshot({ path: `test-results/data-dir-default-${width}.png` })

    // 打开系统文件夹选择器：选中后记下，重新打开 Milo 后生效。
    await section.getByRole('button', { name: '选择文件夹…' }).click()
    await expect(section.getByRole('status')).toHaveText('已保存，重新打开 Milo 后改用新目录。')
    await expect(section.locator('.task-data-path')).toHaveText('/Users/me/.milo')
    await expect(section.locator('.task-data-footnote')).toContainText('重新打开 Milo 后改用 /Volumes/Data/Milo')
    expect(puts.at(-1)).toEqual({ dir: '/Volumes/Data/Milo' })
    await page.screenshot({ path: `test-results/data-dir-pending-${width}.png` })

    // 手动输入：相对路径被拒，并标记输入框。
    await section.getByRole('button', { name: '手动输入路径' }).click()
    const input = section.getByLabel('数据目录路径')
    await expect(input).toBeFocused()
    await input.fill('relative/dir')
    await section.getByRole('button', { name: '使用这个目录' }).click()
    await expect(input).toHaveAttribute('aria-invalid', 'true')
    await expect(section.getByRole('alert')).toContainText('请填写绝对路径')
    await input.fill('/Users/me/Documents/Milo')
    await section.getByRole('button', { name: '使用这个目录' }).click()
    await expect(section.locator('.task-data-footnote')).toContainText('/Users/me/Documents/Milo')

    await section.getByRole('button', { name: '恢复默认' }).click()
    await expect(section.getByRole('status')).toHaveText('已保存，继续使用当前目录。')
    await expect(section.locator('.task-data-footnote')).toHaveCount(0)
    expect(puts.at(-1)).toEqual({ dir: '' })
  })
}

test('正在使用自定义目录时显示徽标，恢复默认要重新打开', async ({ page }) => {
  const { section } = await openGeneral(page, 1280, { initial: { dir: '/Volumes/Data/Milo', custom: true } })
  await expect(section.locator('.task-data-path')).toHaveText('/Volumes/Data/Milo')
  await expect(section.locator('.task-data-badge')).toHaveText('自定义')
  await section.getByRole('button', { name: '恢复默认' }).click()
  await expect(section.getByRole('status')).toHaveText('已保存，重新打开 Milo 后恢复默认目录。')
  await expect(section.locator('.task-data-footnote')).toContainText('重新打开 Milo 后改用 /Users/me/.milo')
})

test('后端过旧时给出可操作的提示', async ({ page }) => {
  const { section } = await openGeneral(page, 1280, { missing: true })
  await expect(section.getByRole('alert')).toHaveText('后端还是旧版本，不支持设置数据目录。请重新构建并重启后端后再试。')
  await expect(section.getByRole('button', { name: '选择文件夹…' })).toBeDisabled()
})
