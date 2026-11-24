import { expect, test } from '@playwright/test'

// 推理服务的模型不区分 Claude Code 和 Codex：和本机各运行时的模型列在同一个菜单里，选中即可开始对话；
// 新任务以 service:<id> 在远程运行时创建，不需要工作目录。
for (const width of [1440, 390]) {
 test(`推理服务模型可以直接开始对话 ${width}`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => {
   localStorage.setItem('milo.locale', 'zh-CN')
   localStorage.setItem('milo.task.draft.runtime', 'claude-code')
  })
  const created: unknown[] = []
  await page.route('**/api/**', async route => {
   const path = new URL(route.request().url()).pathname
   // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
   if (path === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
   if (route.request().method() === 'POST' && path === '/api/tasks') {
    const body = route.request().postDataJSON()
    created.push(body)
    const task = { id: 'service-task', goal: body.goal, runtime: 'claude-code', model: body.model, status: 'running', session: '', created_at: '', updated_at: '', events: [], plan: [] }
    return route.fulfill({ status: 201, json: { task, active: true } })
   }
   if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [{ id: 'claude-code', name: 'Claude Code', installed: true, available: true, task_capable: true }, { id: 'codex', name: 'Codex', installed: true, available: true, task_capable: true }] } })
   if (path === '/api/model-settings/codex/models') return route.fulfill({ json: { default_model: 'gpt-5.6', models: [{ value: 'gpt-5.6', display_name: 'GPT-5.6' }] } })
   if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [{ runtime: 'claude-code', provider: 'native', base_url: '', model: '', has_api_key: false }] } })
   if (path === '/api/model-settings/claude-code/models') return route.fulfill({ json: { default_model: 'default', models: [{ value: 'default', display_name: 'Default (recommended)' }] } })
   if (path === '/api/inference/models') return route.fulfill({ json: { configured: true, url: 'https://gateway.example', default_model: 'service:team-sonnet', models: [
    { value: 'service:team-sonnet', id: 'team-sonnet', display_name: 'Claude Sonnet 5.5', description: '适合日常问答、写作与编程。', price: '$$', context_window: 1000000 },
    { value: 'service:team-flash', id: 'team-flash', display_name: 'DeepSeek V4 Flash', description: '便宜快速。', price: '$', context_window: 128000 },
   ] } })
   if (path === '/api/tasks') return route.fulfill({ json: [] })
   return route.fulfill({ json: [] })
  })
  await page.goto('/')
  const trigger = page.getByRole('button', { name: '选择模型', exact: true })
  await trigger.click()
  const menu = page.locator('.model-catalog')
  // 打开时停在当前运行时（Claude Code）的模型列表；返回第一级再进入推理服务。
  await expect(menu.getByRole('button', { name: 'Default (recommended)', exact: true })).toBeVisible()
  await menu.getByRole('button', { name: '返回运行时列表' }).click()
  await expect(menu.getByRole('button', { name: 'Milo 推理服务', exact: true })).toContainText('2 个模型')
  await menu.getByRole('button', { name: 'Milo 推理服务', exact: true }).click()
  await expect(menu.getByRole('button', { name: 'Claude Sonnet 5.5', exact: true })).toBeVisible()
  await expect(menu.getByText('$$', { exact: true })).toBeVisible()
  await expect(menu.getByText('1M', { exact: true })).toBeVisible()
  const bounds = await menu.boundingBox()
  expect(bounds!.x).toBeGreaterThanOrEqual(0)
  expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width)
  // 选本机 Codex：即使只有一个模型，点运行时也先进入它的模型列表，再选模型；按钮标出运行时。再搜索换成推理服务的模型：只显示模型名。
  await menu.getByRole('button', { name: '返回运行时列表' }).click()
  await menu.getByRole('button', { name: 'Codex（本机）', exact: true }).click()
  await menu.getByRole('button', { name: 'GPT-5.6', exact: true }).click()
  await expect(trigger).toContainText('GPT-5.6')
  await expect(page.locator('.model-trigger-runtime')).toHaveText('Codex')
  await trigger.click()
  await menu.getByRole('textbox', { name: '搜索模型' }).fill('flash')
  await expect(menu.getByRole('button', { name: 'Claude Sonnet 5.5', exact: true })).toHaveCount(0)
  await menu.getByRole('button', { name: 'DeepSeek V4 Flash', exact: true }).click()
  await expect(trigger).toContainText('DeepSeek V4 Flash')
  await expect(page.locator('.model-trigger-runtime')).toHaveCount(0)
  await page.getByRole('textbox').first().fill('你好')
  await page.keyboard.press('Enter')
  await expect.poll(() => created.length).toBe(1)
  // 推理服务的模型在远程运行时执行：Agent 在推理服务器上，文件和命令回到本机。
  expect(created[0]).toMatchObject({ goal: '你好', runtime: 'remote', model: 'service:team-flash' })
  expect(created[0]).not.toHaveProperty('workspace_id')
 })
}
