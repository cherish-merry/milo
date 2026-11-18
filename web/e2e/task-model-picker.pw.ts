import { expect, test } from '@playwright/test'
import type { Task } from '../src/task/model'

const names: Record<string, string> = { 'claude-code': 'Claude Code', codex: 'Codex' }

// 已有任务的模型菜单分两级：先选运行时，再选模型（可以中途切换运行时）；打开时停在当前运行时的模型列表。
// 每个运行时的模型目录只读一次，点刷新才重新读。
for (const width of [1440, 390]) {
 for (const runtime of ['claude-code', 'codex']) {
  test(`任务模型菜单先选运行时再选模型 ${runtime} ${width}`, async ({ page }, info) => {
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
    if (path === '/api/model-settings/codex/models') return route.fulfill({ json: { default_model: 'gpt-5.6', models: [{ value: 'gpt-5.6', display_name: 'GPT-5.6' }, { value: 'configured-model', display_name: 'configured-model', connection: 'custom' }] } })
    return route.fulfill({ json: [] })
   })
   await page.goto('/')
   const trigger = page.getByRole('button', { name: '选择模型', exact: true })
   await expect(trigger).toContainText(names[runtime])
   await trigger.click()
   const menu = page.locator('.model-catalog')
   const other = runtime === 'claude-code' ? 'codex' : 'claude-code'
   const rowsOf = (id: string) => id === 'claude-code' ? 6 : 2
   const selectedValue = runtime === 'claude-code' ? 'fable' : 'configured-model'
   const selectedName = runtime === 'claude-code' ? 'Fable' : 'configured-model'
   const configured = menu.getByRole('button', { name: selectedName, exact: true })
   const level = (id: string) => menu.locator('section', { hasText: `${names[id]} · 本机` })
   const runtimeRow = (id: string) => menu.getByRole('button', { name: `${names[id]}（本机）`, exact: true })
   const back = menu.getByRole('button', { name: '返回运行时列表' })
   const count = (id: string) => discovered.filter(path => path === `/api/model-settings/${id}/models`).length
   // 打开时直接停在当前运行时的模型列表（第二级），只列这个运行时的模型，也只读这一个运行时的目录。
   await expect(level(runtime).locator('.model-row')).toHaveCount(rowsOf(runtime))
   await expect(level(other)).toHaveCount(0)
   await expect(configured).toBeVisible()
   expect(await menu.locator('.model-row-title b').evaluateAll(elements => elements.every(element => element.scrollWidth <= element.clientWidth))).toBe(true)
   await expect(menu.getByRole('textbox', { name: '搜索模型' })).toHaveCount(1)
   if (runtime === 'claude-code') {
    await expect(menu.getByRole('button', { name: 'ark/gpt-6-astra', exact: true })).toBeVisible()
    await expect(menu.getByText('优选', { exact: true })).toHaveCount(0)
   }
   expect([count(runtime), count(other)]).toEqual([1, 0])
   // 返回第一级：每个运行时一行，第二行统一显示模型数（当前运行时只靠高亮区分）；这时才读其他运行时的目录。
   await back.click()
   await expect(runtimeRow(runtime)).toHaveAttribute('aria-pressed', 'true')
   await expect(runtimeRow(runtime)).toContainText(`${rowsOf(runtime)} 个模型`)
   await expect(runtimeRow(runtime)).not.toContainText(runtime === 'claude-code' ? 'Default (recommended)' : 'GPT-5.6')
   await expect(runtimeRow(other)).toHaveAttribute('aria-pressed', 'false')
   await expect(runtimeRow(other)).toContainText(`${rowsOf(other)} 个模型`)
   await expect(menu.locator('.model-row:not(.model-runtime-row)')).toHaveCount(0)
   expect([count('claude-code'), count('codex')]).toEqual([1, 1])
   // 关上再打开：回到当前运行时的模型列表，目录不重新读取。
   await trigger.click()
   await expect(menu).toHaveCount(0)
   await trigger.click()
   await expect(level(runtime).locator('.model-row')).toHaveCount(rowsOf(runtime))
   expect([count('claude-code'), count('codex')]).toEqual([1, 1])
   // 键盘：左箭头回到第一级，上下选中运行时，右箭头进入。
   await page.keyboard.press('ArrowLeft')
   await expect(runtimeRow(other)).toBeVisible()
   await runtimeRow(other).focus()
   await page.keyboard.press('ArrowRight')
   await expect(level(other).locator('.model-row')).toHaveCount(rowsOf(other))
   // 点刷新只重新读这一个运行时。
   await menu.getByRole('button', { name: `刷新 ${names[other]} 模型` }).click()
   await expect.poll(() => count(other)).toBe(2)
   await expect(level(other).locator('.model-row')).toHaveCount(rowsOf(other))
   expect(count(runtime)).toBe(1)
   await expect(menu.getByRole('button', { name: '使用此模型' })).toHaveCount(0)
   // 进入运行时后才能新增、修改自定义模型（已有任务里也可以，连接设置是全局的）：标题栏刷新左边是新增按钮，自定义连接的模型行带修改按钮。
   await expect(level(other).getByRole('button', { name: '新增自定义模型', exact: true })).toHaveCount(1)
   await expect(level(other).getByRole('button', { name: /^修改自定义模型/ })).toHaveCount(other === 'codex' ? 1 : 0)
   await back.click()
   await expect(menu.getByRole('button', { name: /自定义模型/ })).toHaveCount(0)
   await runtimeRow(other).click()
   // 搜索跨所有运行时，结果平铺并标出所属运行时；清空后回到原来的层级。
   const search = menu.getByRole('textbox', { name: '搜索模型' })
   await search.fill('gpt')
   const results = menu.locator('.model-search-results .model-row')
   await expect(results).toHaveCount(2)
   await expect(results.filter({ hasText: 'Claude Code · 本机' })).toHaveCount(1)
   await expect(results.filter({ hasText: 'Codex · 本机' })).toHaveCount(1)
   await search.fill('no-such-model')
   await expect(menu.getByText('没有匹配的模型')).toBeVisible()
   await search.fill('')
   await expect(level(other).locator('.model-row')).toHaveCount(rowsOf(other))
   await back.click()
   await runtimeRow(runtime).click()
   const bounds = await menu.boundingBox()
   expect(bounds!.x).toBeGreaterThanOrEqual(0)
   expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width)
   expect(bounds!.y).toBeGreaterThanOrEqual(0)
   await page.screenshot({ path: info.outputPath('model-menu.png'), fullPage: true })
   await configured.click()
   await expect(trigger).toContainText(selectedName)
   await expect(menu).toHaveCount(0)
   expect(writes).toEqual([{ path: '/api/tasks/model-task/manage', body: { action: 'set_model', model: selectedValue, runtime } }])
   // 选完模型再打开菜单仍用缓存。
   await trigger.click()
   await expect(level(runtime).locator('.model-row')).toHaveCount(rowsOf(runtime))
   await expect(configured).toHaveAttribute('aria-pressed', 'true')
   expect([count('claude-code'), count('codex')]).toEqual(runtime === 'claude-code' ? [1, 2] : [2, 1])
   await page.reload()
   await expect(trigger).toContainText(selectedName)
  })
 }
}
