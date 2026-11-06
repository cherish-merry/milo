import { expect, test } from '@playwright/test'
import type { Task } from '../src/task/model'

const names: Record<string, string> = { 'claude-code': 'Claude Code', codex: 'Codex' }

// 已有任务的模型菜单：只能在任务自己的运行时内切换，其他运行时和推理服务说明需要新建任务。
for (const width of [1440, 390]) {
 for (const runtime of ['claude-code', 'codex']) {
  test(`任务模型菜单按运行时分组 ${runtime} ${width}`, async ({ page }, info) => {
   await page.setViewportSize({ width, height: 900 })
   await page.addInitScript(() => {
    localStorage.setItem('milo.locale', 'zh-CN')
    localStorage.setItem('milo.task.selected', 'model-task')
   })
   const task: Task = { id: 'model-task', goal: '模型切换验证', runtime, model: '', status: 'paused', session: 'existing-session', created_at: '', updated_at: '', events: [], plan: [] }
   const writes: unknown[] = [], discovered: string[] = []
   await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (route.request().method() !== 'GET') {
     const body = route.request().postDataJSON()
     writes.push({ path, body })
     if (path === '/api/tasks/model-task/manage' && body.action === 'set_model') {
      task.model = body.model
      return route.fulfill({ json: { task, active: false } })
     }
     return route.fulfill({ status: 400, json: { error: 'Unexpected mutation' } })
    }
    if (path === '/api/tasks') return route.fulfill({ json: [task] })
    if (path === '/api/tasks/model-task') return route.fulfill({ json: { task, active: false } })
    if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: ['claude-code', 'codex'].map(id => ({ id, name: names[id], installed: true, available: true, task_capable: true })) } })
    if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [{ runtime, provider: 'native', base_url: '', model: '', has_api_key: false }] } })
    if (path.startsWith('/api/model-settings/') && path.endsWith('/models')) discovered.push(path)
    if (path === '/api/model-settings/claude-code/models') return route.fulfill({ json: { default_model: 'default', models: [{ value: 'default', display_name: 'Default (recommended)' }, { value: 'opus', display_name: 'Opus 5' }, { value: 'fable', display_name: 'Fable' }, { value: 'sonnet', display_name: 'Sonnet 5' }, { value: 'haiku', display_name: 'Haiku 4.5' }, { value: 'ark/gpt-6-astra', display_name: 'ark/gpt-6-astra' }] } })
    if (path === '/api/model-settings/codex/models') return route.fulfill({ json: { default_model: 'gpt-5.6', models: [{ value: 'gpt-5.6', display_name: 'GPT-5.6' }, { value: 'configured-model', display_name: 'configured-model' }] } })
    return route.fulfill({ json: [] })
   })
   await page.goto('/')
   const trigger = page.getByRole('button', { name: '选择模型', exact: true })
   await expect(trigger).toContainText(names[runtime])
   await trigger.click()
   const menu = page.locator('.model-catalog')
   const selectedValue = runtime === 'claude-code' ? 'fable' : 'configured-model'
   const selectedName = runtime === 'claude-code' ? 'Fable' : 'configured-model'
   const configured = menu.getByRole('button', { name: selectedName, exact: true })
   await expect(configured).toBeVisible()
   expect(await menu.locator('.model-row-title b').evaluateAll(elements => elements.every(element => element.scrollWidth <= element.clientWidth))).toBe(true)
   await expect(menu.getByRole('textbox', { name: '搜索模型' })).toHaveCount(1)
   const own = menu.locator('section', { hasText: `${names[runtime]} · 本机` })
   await expect(own.locator('.model-row')).toHaveCount(runtime === 'claude-code' ? 6 : 2)
   if (runtime === 'claude-code') {
    await expect(menu.getByRole('button', { name: 'ark/gpt-6-astra', exact: true })).toBeVisible()
    await expect(menu.getByText('优选', { exact: true })).toHaveCount(0)
   }
   // 另一个运行时不识别、不列出，只说明需要新建任务；Codex 任务也不能换成推理服务的模型。
   const other = runtime === 'claude-code' ? 'codex' : 'claude-code'
   await expect(menu.getByText(`这个任务由 ${names[runtime]} 执行，${names[other]} 的模型需要新建任务使用`)).toBeVisible()
   await expect(menu.locator('section', { hasText: `${names[other]} · 本机` }).locator('.model-row')).toHaveCount(0)
   if (runtime === 'codex') await expect(menu.getByText('这个任务由 Codex 执行，推理服务的模型需要新建任务使用')).toBeVisible()
   expect(discovered.every(path => path.includes(runtime))).toBe(true)
   await expect(menu.getByRole('button', { name: '使用此模型' })).toHaveCount(0)
   await expect(menu.getByRole('button', { name: /自定义模型/ })).toHaveCount(0)
   const bounds = await menu.boundingBox()
   expect(bounds!.x).toBeGreaterThanOrEqual(0)
   expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width)
   expect(bounds!.y).toBeGreaterThanOrEqual(0)
   await page.screenshot({ path: info.outputPath('model-menu.png'), fullPage: true })
   await configured.click()
   await expect(trigger).toContainText(selectedName)
   await expect(menu).toHaveCount(0)
   expect(writes).toEqual([{ path: '/api/tasks/model-task/manage', body: { action: 'set_model', model: selectedValue } }])
   await page.reload()
   await expect(trigger).toContainText(selectedName)
  })
 }
}
