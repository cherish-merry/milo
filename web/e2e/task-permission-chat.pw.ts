import { expect, test } from '@playwright/test'

for (const width of [1440, 390]) for (const allow of [true, false]) test(`聊天内单次审批 ${width} ${allow}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'approval') })
  let answered = false, posts = 0
  const task = { id: 'approval', goal: '测试单次授权', runtime: 'claude-code', status: 'running', plan: [], events: [] }
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (route.request().method() === 'POST') {
      expect(path).toBe('/api/tasks/approval/permissions/request-1/answer')
      expect(route.request().postDataJSON()).toEqual({ allow })
      posts++; answered = true
      return route.fulfill({ json: { accepted: true } })
    }
    if (path.endsWith('/permissions')) return route.fulfill({ json: answered ? [] : [{ id: 'request-1', task_id: 'approval', session_id: 's', tool_use_id: 'tool-1', tool: 'Bash', input: { command: 'touch marker' }, reason: '需要写入文件' }] })
    return route.fulfill({ json: path === '/api/tasks' ? [task] : { task, active: true } })
  })
  await page.goto('/')
  const pending = page.getByLabel('待授权操作')
  await expect(pending).toContainText('touch marker')
  await expect(pending).toContainText('需要写入文件')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(pending.getByRole('button', { name: '仅允许这次' })).toBeEnabled()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath(`approval-${width}-${allow}.png`), fullPage: true })
  await pending.getByRole('button', { name: allow ? '仅允许这次' : '拒绝' }).click()
  await expect(pending).toHaveCount(0)
  expect(posts).toBe(1)
})

for (const width of [1440, 390]) test(`权限失败使用普通对话 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'permission') })
  const task = { id: 'permission', goal: '创建配置评审分组', status: 'blocked', plan: [], events: [
    { seq: 1, kind: 'started', time: '' },
    { seq: 2, kind: 'progress', time: '', progress: { Kind: 'denied', Tool: 'Bash', ToolUseID: 'call-private', Detail: 'Permission denied by classifier. Reason: [Modify Shared Resources]', InputEvidence: '{"description":"创建配置评审分组","command":"workbench create"}', IsError: true } },
    { seq: 3, kind: 'failed', time: '', text: '工具授权被运行时拒绝；已保留证据并停止，不自动重试或回退权限模式' },
  ] }
  await page.route('**/api/**', route => { expect(route.request().method()).toBe('GET'); return route.fulfill({ json: new URL(route.request().url()).pathname === '/api/tasks' ? [task] : { task, active: false } }) })
  await page.goto('/')
  const body = page.locator('.assistant-body')
  await expect(body).toHaveCount(1)
  await expect(body).toContainText('修改共享资源')
  await expect(body).toContainText('claude --permission-mode manual')
  await expect(body).not.toContainText('call-private')
  await expect(body).not.toContainText('Reason:')
  await expect(page.locator('.permission-notice, .permission-info')).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath(`permission-${width}.png`), fullPage: true })
})
