import { expect, test, type Page } from '@playwright/test'
import type { Task } from '../src/task/model'

// 回归：点进运行时（第二级）之后可以新增、修改 Milo 自定义模型；每个运行时可以有多条自定义连接，
// 同名模型在不同地址上也分得开，改一条不影响另一条。新任务和已有任务都可以。只用模拟接口，不碰真实的模型设置和密钥。
type Connection = { id: string; base_url: string; model: string; has_api_key: boolean }
async function mock(page: Page, task?: Task) {
  const writes: { method: string; path: string; body?: Record<string, unknown> }[] = []
  const connections: Connection[] = []
  const settings = () => ({ runtime: 'codex', provider: connections.length ? 'openai-responses' : 'native', base_url: connections[0]?.base_url ?? '', model: connections[0]?.model ?? '', has_api_key: !!connections.length, connections })
  await page.addInitScript(selected => {
    localStorage.setItem('milo.locale', 'zh-CN')
    if (selected) localStorage.setItem('milo.task.selected', selected)
  }, task?.id || '')
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (path === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    const method = route.request().method()
    if (method !== 'GET') {
      const body = route.request().postDataJSON() ?? undefined
      writes.push({ method, path, body })
      if (method === 'POST' && path === '/api/model-settings/codex/connections') {
        const connection = { id: `c${connections.length + 1}`, base_url: body.base_url, model: body.model, has_api_key: true }
        connections.push(connection)
        return route.fulfill({ json: { settings: settings(), connection } })
      }
      const match = path.match(/^\/api\/model-settings\/codex\/connections\/(\w+)$/)
      const connection = match && connections.find(item => item.id === match[1])
      if (method === 'PUT' && connection) {
        Object.assign(connection, { base_url: body.base_url, model: body.model })
        return route.fulfill({ json: { settings: settings(), connection } })
      }
      return route.fulfill({ status: 400, json: { error: 'Unexpected mutation' } })
    }
    if (path === '/api/tasks') return route.fulfill({ json: task ? [task] : [] })
    if (task && path === `/api/tasks/${task.id}`) return route.fulfill({ json: { task, active: false } })
    if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [{ id: 'claude-code', name: 'Claude Code', installed: true, available: true, task_capable: true }, { id: 'codex', name: 'Codex', installed: true, available: true, task_capable: true }] } })
    if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [settings()] } })
    if (path === '/api/model-settings/claude-code/models') return route.fulfill({ json: { default_model: 'default', models: [{ value: 'default', display_name: 'Default' }, { value: 'opus', display_name: 'Opus' }] } })
    if (path === '/api/model-settings/codex/models') {
      // 与后端一致：第一条配置了某个模型的连接用模型名，同名的其余连接用 milo-custom:<id>。
      const seen = new Set<string>()
      const models = [{ value: 'gpt-5.6', display_name: 'GPT-5.6', connection: 'native' }, ...connections.map(item => {
        const value = seen.has(item.model) ? `milo-custom:${item.id}` : item.model
        seen.add(item.model)
        return { value, display_name: item.model, connection: 'custom', connection_id: item.id, connection_host: new URL(item.base_url).host }
      })]
      return route.fulfill({ json: { default_model: 'gpt-5.6', models } })
    }
    return route.fulfill({ json: [] })
  })
  return writes
}

async function openCodex(page: Page) {
  const menu = page.locator('.model-catalog')
  const level = menu.locator('section', { hasText: 'Codex · 本机' })
  if (!(await level.count())) {
    await menu.getByRole('button', { name: '返回运行时列表' }).click()
    await expect(menu.getByRole('button', { name: /自定义模型/ })).toHaveCount(0)
    await menu.getByRole('button', { name: 'Codex（本机）', exact: true }).click()
  }
  await expect(level).toBeVisible()
  return level
}

const row = (level: ReturnType<Page['locator']>, host: string, model = 'ark/gpt-6-astra') => level.locator('.model-row', { has: level.page().locator('b', { hasText: new RegExp(`^${model.replace(/[/.]/g, '\\$&')}$`) }) }).and(level.locator(`[title*="${host}"]`))

async function addConnection(page: Page, host: string) {
  const level = await openCodex(page)
  const actions = level.locator('.model-level-header .model-section-actions button')
  await expect(actions.nth(0)).toHaveAttribute('aria-label', '新增自定义模型')
  await expect(actions.nth(1)).toHaveAttribute('aria-label', '刷新 Codex 模型')
  await level.getByRole('button', { name: '新增自定义模型', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading')).toHaveText('新增自定义模型 · Codex')
  await expect(dialog).not.toContainText('替换')
  await expect(dialog.getByLabel('Base URL')).toHaveValue('')
  await dialog.getByLabel('Base URL').fill(`https://${host}`)
  await dialog.getByLabel('API key').fill('dummy-key')
  await dialog.getByLabel('模型', { exact: true }).fill('ark/gpt-6-astra')
  await dialog.getByRole('button', { name: '保存' }).click()
  await expect(dialog).toHaveCount(0)
}

async function addAndEdit(page: Page, writes: { method: string; path: string; body?: Record<string, unknown> }[], inTask: boolean) {
  const trigger = page.getByRole('button', { name: '选择模型', exact: true })
  // 新增第一条连接。
  await trigger.click()
  await addConnection(page, 'a.example.com')
  expect(writes.at(-1)).toEqual({ method: 'POST', path: '/api/model-settings/codex/connections', body: { base_url: 'https://a.example.com', model: 'ark/gpt-6-astra', api_key: 'dummy-key' } })
  // 新任务直接选上新模型；已有任务只改设置，不替任务换模型。
  await expect(trigger).toContainText(inTask ? 'GPT-5.6' : 'ark/gpt-6-astra')
  // 再新增一条同名模型、不同地址的连接：不替换第一条，两条都列出，各标出主机。
  await trigger.click()
  await addConnection(page, 'b.example.com')
  expect(writes.at(-1)?.method).toBe('POST')
  await trigger.click()
  let level = await openCodex(page)
  await expect(row(level, 'a.example.com')).toHaveCount(1)
  await expect(row(level, 'b.example.com')).toHaveCount(1)
  await expect(row(level, 'b.example.com')).toHaveAttribute('title', /Milo 自定义连接 · b\.example\.com/)
  // 新任务选中的是刚新增的第二条；已有任务仍是原来的模型。
  await expect(row(level, 'b.example.com')).toHaveAttribute('aria-pressed', inTask ? 'false' : 'true')
  await expect(row(level, 'a.example.com')).toHaveAttribute('aria-pressed', 'false')
  await expect(level.getByRole('button', { name: 'GPT-5.6', exact: true })).toHaveAttribute('aria-pressed', inTask ? 'true' : 'false')
  // 修改第二条（悬停出现的修改按钮）：预填这条连接，只改它。
  await row(level, 'b.example.com').hover()
  await level.getByRole('button', { name: '修改自定义模型 ark/gpt-6-astra · b.example.com' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading')).toHaveText('修改自定义模型 · Codex')
  await expect(dialog.getByLabel('Base URL')).toHaveValue('https://b.example.com')
  await expect(dialog.getByLabel('模型', { exact: true })).toHaveValue('ark/gpt-6-astra')
  await dialog.getByLabel('模型', { exact: true }).fill('ark/gpt-6-astra-pro')
  await dialog.getByRole('button', { name: '保存' }).click()
  await expect(dialog).toHaveCount(0)
  // 地址没变时密钥留空即保留，不发送密钥；按 id 只改这一条。
  expect(writes.at(-1)).toEqual({ method: 'PUT', path: '/api/model-settings/codex/connections/c2', body: { base_url: 'https://b.example.com', model: 'ark/gpt-6-astra-pro' } })
  await expect(trigger).toContainText(inTask ? 'GPT-5.6' : 'ark/gpt-6-astra-pro')
  // 保存后目录立即重新读取：改过的那条显示新模型，另一条不受影响。
  await trigger.click()
  level = await openCodex(page)
  await expect(row(level, 'b.example.com', 'ark/gpt-6-astra-pro')).toHaveCount(1)
  await expect(row(level, 'a.example.com')).toHaveCount(1)
  await expect(row(level, 'b.example.com')).toHaveCount(0)
  // 全程只调用了连接接口：已有任务没有被替换模型。
  expect(writes.map(write => `${write.method} ${write.path}`)).toEqual(['POST /api/model-settings/codex/connections', 'POST /api/model-settings/codex/connections', 'PUT /api/model-settings/codex/connections/c2'])
}

test('新任务：进入运行时后新增多条自定义模型并修改其中一条', async ({ page }) => {
  const writes = await mock(page)
  await page.goto('/')
  await addAndEdit(page, writes, false)
})

test('已有任务：进入运行时后新增多条自定义模型并修改其中一条，不替任务换模型', async ({ page }) => {
  const task: Task = { id: 'conn-task', goal: '连接验证', runtime: 'codex', model: '', status: 'paused', session: 's', created_at: '', updated_at: '', events: [], plan: [] }
  const writes = await mock(page, task)
  await page.goto('/')
  await addAndEdit(page, writes, true)
})

test('触屏上自定义模型行的修改按钮常驻', async ({ browser }) => {
  const context = await browser.newContext({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } })
  const page = await context.newPage()
  const writes = await mock(page)
  await page.goto('/')
  await addAndEdit(page, writes, false)
  await expect(page.locator('.model-row-edit').first()).toHaveCSS('opacity', '1')
  await context.close()
})
