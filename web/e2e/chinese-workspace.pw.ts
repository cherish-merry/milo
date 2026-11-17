import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task } from '../src/task/model'

// 复用现有执行快照测试的真实前端与隔离 API 路由方式；不连接模型或业务服务。
const start = Date.parse('2026-10-12T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()
function fixture(): Task {
  return { id: 'zh-sample', name: '中文交付验证：实现、检查与确认', goal: '创建中文示例并验证结果，仅使用模拟数据。', status: 'running', session: 'zh-session', created_at: time(0), updated_at: time(10),
    events: [{ seq: 1, kind: 'user', time: time(0), text: '请实现中文示例，并给出可核对的结果。' }, { seq: 2, kind: 'started', time: time(0) }],
    flow_reference: { flow_id: 'zh-flow', name: '中文示例交付', version: 'v1', guidance: '{}', edges: [], nodes: [
      { id: 'build', title: '实现中文示例', objective: '实现示例', deliverable: '中文实现说明', criteria: '键盘可操作，窄屏无溢出' },
      { id: 'verify', title: '核对交付结果', objective: '验证结果', deliverable: '中文验证记录', criteria: '核对所有检查项', depends_on: ['build'] },
    ] }, plan: [{ id: 'build-step', reference_node_id: 'build', summary: '实现中文示例', status: 'in_progress', evidence: ['write-zh'] }, { id: 'verify-step', reference_node_id: 'verify', summary: '核对交付结果', status: 'pending', evidence: ['check-zh'] }] }
}
function progress(task: Task, kind: string, detail: string, tool = '', id = '', node = 'build') {
  task.events.push({ seq: task.events.length + 1, kind: 'progress', time: time(task.events.length), milestone_ids: [`${node}-step`], reference_node_ids: [node], progress: { Kind: kind, Detail: detail, Summary: '', Tool: tool, ToolUseID: id, IsError: false } })
}
async function setup(page: Page, task?: Task) {
  let polls = 0, previewFails = true, runtimeFails = false
  const unexpected: string[] = [], errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.clock.setFixedTime(new Date(start + 10_000))
  await page.addInitScript(selected => { localStorage.clear(); if (selected) localStorage.setItem('milo.task.selected', selected) }, task?.id)
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (route.request().method() === 'GET') {
      if (path === '/api/debug') return route.fulfill({ json: { debug_prompts: false } })
      if (path === '/api/flows') return route.fulfill({ json: [] })
      if (path === '/api/skills') return route.fulfill({ json: { skills: [], roots: [] } })
      if (path === '/api/runtimes') return runtimeFails ? route.fulfill({ status: 503, json: { error: '模拟检测失败' } }) : route.fulfill({ json: { runtimes: [{ id: 'claude-code', name: '本地模拟运行时', installed: true, available: true, task_capable: true }, { id: 'mock-unavailable', name: '尚未接入的模拟运行时', installed: true, available: false, task_capable: false }] } })
      if (path === '/api/tasks') return route.fulfill({ json: task ? [task] : [] })
      if (task && path === `/api/tasks/${task.id}`) { polls++; return route.fulfill({ json: { task, active: task.status === 'running' } }) }
      if (task && path === `/api/tasks/${task.id}/artifacts/zh-output`) return previewFails ? route.fulfill({ status: 404 }) : route.fulfill({ contentType: 'text/plain', body: '# 中文实现说明\n\n示例已完成，等待人工验收。\n\n- 键盘操作已核对\n- 窄屏布局已核对' })
    }
    unexpected.push(`${route.request().method()} ${path}`)
    return route.fulfill({ status: 501, json: { error: '隔离测试禁止此请求' } })
  })
  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')
  expect(await page.evaluate(() => localStorage.getItem('milo.locale'))).toBeNull()
  return {
    async poll() { const old = polls; await expect.poll(() => polls).toBeGreaterThan(old) },
    previewReady() { previewFails = false }, runtimeFail() { runtimeFails = true },
    verify() { expect(unexpected).toEqual([]); expect(errors).toEqual([]) },
  }
}
async function shot(page: Page, name: string, width: number) {
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: resolve(process.cwd(), '../../attachments', `ckz15-zh-${name}-${width}.png`), fullPage: true })
}
for (const width of [1440, 390]) {
  test(`中文默认：执行摘要、嵌套、计时、节点、产出和待确认 ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1000 })
    const task = fixture()
    progress(task, 'text_delta', '正在理解中文需求。')
    progress(task, 'tool_use', '写入中文示例说明', 'Write', 'write-zh')
    const api = await setup(page, task)
    const chat = page.locator('.task-chat'), summary = chat.locator('.task-activity-summary'), group = chat.locator('.process-toggle')
    await expect(summary).toHaveCount(1)
    await expect(summary).toHaveText('正在理解中文需求。')
    await expect(group).toContainText('1 步操作')
    await expect(group).toContainText('已用时 10 秒')
    await group.click()
    const operation = chat.locator('.task-operation').first().getByRole('button')
    await operation.click()
    progress(task, 'tool_result', '中文示例说明已保存', 'Write', 'write-zh')
    progress(task, 'text_delta', '正在核对键盘操作与窄屏布局。')
    await api.poll()
    await expect(summary).toHaveCount(1)
    await expect(summary).toHaveText('正在核对键盘操作与窄屏布局。')
    await expect(chat).not.toContainText('正在理解中文需求。')
    await expect(operation).toHaveAttribute('aria-expanded', 'true')
    await expect(group).toHaveAttribute('aria-expanded', 'true')
    await expect(chat.locator('.tool-evidence')).toContainText('中文示例说明已保存')
    await page.clock.setFixedTime(new Date(start + 15_000))
    await expect(group).toContainText('已用时 15 秒')
    progress(task, 'tool_use', '核对中文交付检查项', 'Bash', 'check-zh', 'verify')
    progress(task, 'tool_result', '全部模拟检查通过', 'Bash', 'check-zh', 'verify')
    progress(task, 'tool_result', '全部模拟检查通过', 'Bash', 'check-zh', 'verify')
    await api.poll()
    await expect(group).toContainText('2 步操作')
    await expect(chat.locator('.task-operation')).toHaveCount(2)
    await shot(page, 'running', width)
    await page.locator('[data-node-id="build-step"]').click()
    const detail = page.locator('.task-node-detail')
    await expect(detail).not.toContainText('中文实现说明')
    await expect(detail.getByText('执行步骤', { exact: true })).toHaveCount(0)
    await expect(detail.locator('.process-toggle')).toHaveCount(0)
    await expect(detail.locator('strong')).toHaveText('进行中')
    await expect(detail).not.toContainText('写入中文示例说明')
    await expect(chat).toContainText('写入中文示例说明')
    await expect(chat).toContainText('核对中文交付检查项')
    await expect(detail).not.toContainText('核对中文交付检查项')
    task.plan[0] = { ...task.plan[0], status: 'reported', artifact_ids: ['zh-output'] }
    task.artifacts = [{ id: 'zh-output', name: '中文实现说明.md', sha256: 'mock-hash', size: 80, evidence_id: 'write-zh', created_at: time(20) }]
    task.events.push({ seq: task.events.length + 1, time: time(20), kind: 'proposal', proposal: { text: '中文示例已实现。', milestones: [task.plan[0]], continue: true } })
    await api.poll()
    await expect(detail.locator('strong')).toHaveText('已完成')
    await expect(detail).not.toContainText('不代表人工验收通过')
    await expect(detail).not.toContainText('运行时证据校验')
    await expect(page.locator('[data-node-id="build-step"]')).toHaveClass(/node-succeeded/)
    await expect(detail.locator('.process-toggle')).toHaveCount(0)
    await expect(group).toHaveAttribute('aria-expanded', 'true')
    await expect(operation).toHaveAttribute('aria-expanded', 'true')
    await expect(page.locator('.task-global-outputs')).toHaveCount(0)
    await expect(detail).toContainText('中文实现说明.md')
    await shot(page, 'completed-node', width)
    await detail.getByRole('button', { name: '预览 · 中文实现说明.md', exact: true }).click()
    await expect(detail.getByRole('alert')).toContainText('预览失败 (404)')
    await shot(page, 'preview-error', width)
    api.previewReady()
    await detail.getByRole('button', { name: '重试', exact: true }).click()
    await expect(detail.getByRole('heading', { name: '中文实现说明', exact: true })).toBeVisible()
    await expect(detail.getByRole('link', { name: '下载 · 中文实现说明.md' })).toBeVisible()
    await detail.locator('.task-artifact-preview').scrollIntoViewIfNeeded()
    await shot(page, 'output', width)
    task.status = 'completed'; task.updated_at = time(42)
    task.events.push({ seq: task.events.length + 1, time: time(42), kind: 'completed', text: '中文示例交付完成，请核对结果。' })
    await api.poll()
    await expect(group).toContainText('用时 42 秒')
    await page.clock.setFixedTime(new Date(start + 120_000))
    await api.poll()
    await expect(group).toContainText('用时 42 秒')
    await expect(group.locator('.working')).toHaveCount(0)
    await expect(page.locator('.task-pending-confirmation')).toHaveCount(0)
    task.status = 'waiting_input'
    task.decisions = [{ id: 'zh-choice', session: task.session, question: { question: '接下来先核对哪项结果？', reason: '仅确认模拟检查顺序，不执行外部操作。', type: 'select', options: ['键盘操作', '窄屏布局'] } }]
    await api.poll()
    await expect(chat.getByRole('group', { name: '接下来先核对哪项结果？', exact: true })).toBeVisible()
    await expect(chat.locator('textarea')).toBeHidden()
    await expect(page.locator('.task-pending-confirmation')).toHaveCount(0)
    await shot(page, 'pending', width)
    if (width === 390) {
      await page.getByRole('button', { name: '收起结果面板', exact: true }).click()
      await chat.locator('.composer-ask').scrollIntoViewIfNeeded()
      await shot(page, 'pending-chat', width)
    }
    api.verify()
  })
  test(`中文默认：侧栏、设置、运行时、错误和空状态 ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1000 })
    const api = await setup(page)
    await expect(page.getByRole('heading', { name: '你想完成什么？' })).toBeVisible()
    await shot(page, 'empty', width)
    await page.getByRole('button', { name: '选择模型', exact: true }).click()
    // 模型菜单第一级列出本机运行时；不可用的运行时就地说明原因，进入后也没有可选的模型。
    await page.locator('.model-catalog').getByRole('button', { name: '返回运行时列表' }).click()
    const unavailable = page.locator('.model-catalog .model-runtime-row', { hasText: '尚未接入的模拟运行时' })
    await expect(unavailable).toContainText('尚未接入任务协议')
    await shot(page, 'model-selector', width)
    await unavailable.click()
    const level = page.locator('.model-catalog section', { hasText: '尚未接入的模拟运行时' })
    await expect(level).toContainText('尚未接入任务协议')
    await expect(level.locator('.model-row')).toHaveCount(0)
    await page.keyboard.press('Escape')
    if (width === 390) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
    await shot(page, 'sidebar', width)
    await page.getByRole('button', { name: '设置', exact: true }).click()
    await expect(page.getByRole('heading', { name: '运行时', exact: true })).toBeVisible()
    await expect(page.getByLabel('默认运行时', { exact: true })).toBeVisible()
    await shot(page, 'settings-runtime', width)
    await page.getByRole('button', { name: '通用', exact: true }).click()
    await expect(page.getByText('界面与回复语言')).toBeVisible()
    await expect(page.locator('select')).toHaveValue('zh-CN')
    await shot(page, 'settings-language', width)
    await page.getByRole('button', { name: '运行时', exact: true }).click()
    api.runtimeFail()
    await page.getByRole('button', { name: '重新检测', exact: true }).click()
    await expect(page.getByRole('alert')).toHaveText('检测失败，请重试。')
    await shot(page, 'runtime-error', width)
    await page.getByRole('button', { name: '返回工作区', exact: true }).click()
    await page.getByRole('button', { name: '插件', exact: true }).click(); await page.getByRole('tab', { name: 'Flow', exact: true }).click()
    await expect(page.getByText('暂无 Flow。你仍可直接创建任务。')).toBeVisible()
    await shot(page, 'empty-library', width)
    api.verify()
  })
}
