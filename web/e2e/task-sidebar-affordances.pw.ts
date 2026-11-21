import { expect, test } from '@playwright/test'

for (const touch of [false, true]) test(`任务侧栏省略标题与操作可达性 ${touch ? '触屏' : '鼠标'}`, async ({ browser }, info) => {
 const context = await browser.newContext({ hasTouch: touch, viewport: { width: touch ? 390 : 1440, height: 900 } })
 const page = await context.newPage()
 await page.addInitScript(() => { localStorage.setItem('milo.locale', 'en'); localStorage.setItem('milo.task.sidebar-open', 'true') })
 const title = '验证很长的任务标题不会挤出操作按钮或换行'.repeat(10)
 const task = { id: 'sidebar', name: title, goal: title, status: 'paused', session: '', created_at: '', updated_at: '', events: [], plan: [] }
 await page.route('**/api/**', route => {
  const path = new URL(route.request().url()).pathname
  if (path === '/api/tasks') return route.fulfill({ json: [task] })
  if (path === '/api/tasks/sidebar') return route.fulfill({ json: { task, active: false } })
  return route.fulfill({ json: {} })
 })
 await page.goto('/')
 // 目录也是一行（is-folder），任务行是挂在它下面的 is-nested。
 const row = page.locator('.task-list-row.is-nested'), label = row.locator('.task-list-title'), action = row.locator('.recent-trigger')
 await expect(label).toHaveCSS('text-overflow', 'ellipsis'); await expect(label).toHaveCSS('white-space', 'nowrap')
 expect(await label.evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true)
 await expect(row.locator('.task-list-select')).toHaveAttribute('title', title)
 await expect(action).toHaveCSS('opacity', touch ? '1' : '0')
 if (!touch) {
  await row.hover(); await expect(action).toHaveCSS('opacity', '1')
  await page.mouse.move(1000, 800); await expect(action).toHaveCSS('opacity', '0')
  await row.locator('.task-list-select').focus(); await expect(action).toHaveCSS('opacity', '1')
  await page.keyboard.press('Tab'); await expect(action).toBeFocused()
 }
 await action.click(); await expect(page.getByRole('menu')).toBeVisible()
 await page.keyboard.press('Escape'); await expect(action).toBeFocused()
 const settings = page.getByRole('button', { name: 'Settings', exact: true })
 await expect(settings.locator('svg')).toBeVisible(); await expect(settings).toHaveCSS('border-top-width', '0px')
 await page.screenshot({ path: info.outputPath(`sidebar-${touch ? 'touch' : 'desktop'}.png`) })
 await row.locator('.task-list-select').click()
 if (!touch) {
  await page.mouse.move(1000, 800); await expect(action).toHaveCSS('opacity', '0')
  await page.getByRole('textbox').focus(); await expect(action).toHaveCSS('opacity', '0')
  await row.hover(); await expect(action).toHaveCSS('opacity', '1')
  await action.click(); await page.mouse.move(1000, 800)
  await expect(action).toHaveAttribute('aria-expanded', 'true'); await expect(action).toHaveCSS('opacity', '1')
  await page.keyboard.press('Escape'); await expect(action).toBeFocused()
  await expect(page.getByRole('heading', { name: 'Execution workflow' })).toBeVisible()
 }
 await context.close()
})
