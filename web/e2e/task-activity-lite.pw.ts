import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task, TaskEvent } from '../src/task/model'

// 过程区：运行中始终只有头部、当前旁白和当前一步一行；点当前一步只看它自己的内容；点头部看到全部执行（每步一行，不合并）。只用 GET 桩数据，不连后端。
const shots = resolve(process.cwd(), '../.milo/tasks/7708f84e-9071-4273-a9a0-de69bbb95611/deliverables')
const start = Date.parse('2026-11-19T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()
// 1×1 的 PNG，给「读取图片」预览接口的桩用。
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=', 'base64')

type Progress = NonNullable<TaskEvent['progress']>
function progress(task: Task, p: Partial<Progress> & { Kind: string }): TaskEvent {
  return { seq: task.events.length + 1, time: time(task.events.length), kind: 'progress', progress: { Tool: '', ToolUseID: '', Summary: '', Detail: '', IsError: false, ...p } as Progress }
}

// 每段一句旁白加 N 步（读文件和跑命令交替，第 7 步没成功）；running 时最后一步还在跑，否则整轮已完成。
function fixture(segments: [string, number][], running = true): Task {
  const task = { id: 'lite', name: '接着把群和角色做完', goal: '接着把群和角色做完', status: running ? 'running' : 'completed', session: 's', created_at: time(0), updated_at: time(0), decisions: [], plan: [], events: [] as TaskEvent[] } as unknown as Task
  task.events.push({ seq: 1, kind: 'user', text: '接着把群和角色做完', time: time(0) }, { seq: 2, kind: 'started', time: time(0) })
  const push = (p: Partial<Progress> & { Kind: string }) => task.events.push(progress(task, p))
  let tool = 0
  for (const [narration, steps] of segments) {
    push({ Kind: 'text', Detail: narration })
    for (let i = 0; i < steps; i++) {
      const id = `t${++tool}`, read = i % 2 === 0
      push({ Kind: 'tool_use', Tool: read ? 'Read' : 'Bash', ToolUseID: id, Detail: read ? JSON.stringify({ file_path: `/w/file${tool}.go` }) : JSON.stringify({ command: 'go test ./...', description: `跑测试 ${tool}` }) })
      if (tool !== 7) push({ Kind: 'tool_result', Tool: read ? 'Read' : 'Bash', ToolUseID: id, Detail: read ? `     1\tpackage main\n     2\tfunc main() {}` : 'ok' })
      else push({ Kind: 'tool_result', Tool: 'Bash', ToolUseID: id, Detail: 'exit 1', IsError: true })
    }
  }
  if (running) task.events.pop()
  else task.events.push({ seq: task.events.length + 1, time: time(task.events.length), kind: 'completed' })
  task.updated_at = time(task.events.length)
  return task
}

async function open(page: Page, task: Task) {
  await page.clock.setFixedTime(new Date(start + task.events.length * 1000 + 2000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'lite') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) return route.fulfill({ json: { task, active: task.status === 'running' } })
      if (path === `/api/tasks/${task.id}/files`) return route.fulfill({ status: 200, contentType: 'image/png', body: PNG })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.goto('/')
  await expect(page.locator('.task-activity .activity-head')).toBeVisible()
}

const six: [string, number][] = [['先读一下群和角色的方案文档。', 3], ['原型里的头像和职责字段对一下。', 2], ['看看现在的任务数据结构。', 3], ['找到前一个任务的会话记录，看它停在哪一步。', 3], ['读一下方案和这些半成品。', 3], ['接上服务端的群接口，再构建一次。', 3]]

test('运行中：头部、当前旁白、当前一步；点它只展开它自己；新一步替换并收着；新旁白清空', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 })
  const task = fixture(six)
  await open(page, task)
  const activity = page.locator('.task-activity')
  await expect(activity.locator('.activity-head')).toHaveAttribute('aria-expanded', 'false')
  await expect(activity.locator('.activity-head')).toContainText('第 17 步')
  const lite = activity.locator('.activity-lite')
  await expect(lite.locator('.activity-text')).toHaveCount(1)
  await expect(lite.locator('.activity-text')).toContainText('接上服务端的群接口')
  // 只有当前一步单独成行：没有别的行，行尾没有「前面 N 步」，也没有 ×N
  const latest = lite.locator('> .activity-tool')
  await expect(latest).toHaveCount(1)
  await expect(latest).toHaveClass(/is-running/)
  await expect(latest).toContainText('file17.go')
  await expect(latest).not.toContainText('前面')
  await expect(latest).not.toContainText('×')
  await expect(latest.locator('.activity-line')).toHaveAttribute('aria-expanded', 'false')
  await expect(lite.locator('.activity-tool')).toHaveCount(1)
  await expect(activity.locator('.activity-body')).toHaveCount(0)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'ticker-running.png') })
  // 点当前一步：只有它自己的内容，前面的步骤不列出来
  await latest.locator('> .activity-line').click()
  await expect(latest.locator('> .activity-line')).toHaveAttribute('aria-expanded', 'true')
  await expect(latest.locator('> .activity-evidence')).toContainText('等待结果')
  await expect(lite.locator('.activity-tool')).toHaveCount(1)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'ticker-open-step.png') })
  // 新一步到了：替换当前一步，收着；要看它再点
  task.events.push(progress(task, { Kind: 'tool_result', Tool: 'Read', ToolUseID: 't17', Detail: 'ok' }))
  task.events.push(progress(task, { Kind: 'tool_use', Tool: 'Edit', ToolUseID: 't18', Detail: JSON.stringify({ file_path: '/w/team.go', old_string: 'owner string', new_string: 'owner_role string' }) }))
  task.updated_at = time(task.events.length)
  await expect(latest).toContainText('team.go', { timeout: 10000 })
  await expect(lite.locator('.activity-tool')).toHaveCount(1)
  await expect(latest.locator('> .activity-line')).toHaveAttribute('aria-expanded', 'false')
  await expect(latest.locator('.activity-evidence')).toHaveCount(0)
  await expect(activity.locator('.activity-head')).toContainText('第 18 步')
  await latest.locator('> .activity-line').click()
  await expect(latest.locator('.activity-diff .is-del')).toContainText('owner string')
  await expect(latest.locator('.activity-diff .is-add')).toContainText('owner_role string')
  await expect(latest).not.toContainText('old_string')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'ticker-edit.png') })
  // 读取图片：点开直接显示图
  task.events.push(progress(task, { Kind: 'tool_result', Tool: 'Edit', ToolUseID: 't18', Detail: 'ok' }))
  task.events.push(progress(task, { Kind: 'tool_use', Tool: 'Read', ToolUseID: 't19', Detail: JSON.stringify({ file_path: '/w/shots/a.png' }) }))
  task.events.push(progress(task, { Kind: 'tool_result', Tool: 'Read', ToolUseID: 't19', Detail: '' }))
  task.updated_at = time(task.events.length)
  await expect(latest).toContainText('a.png', { timeout: 10000 })
  await expect(latest.locator('> .activity-line')).toHaveAttribute('aria-expanded', 'false')
  await latest.locator('> .activity-line').click()
  const image = latest.locator('.activity-image img')
  await expect(image).toHaveAttribute('src', /\/api\/tasks\/lite\/files\?path=%2Fw%2Fshots%2Fa\.png$/)
  await expect.poll(() => image.evaluate(el => (el as HTMLImageElement).naturalWidth)).toBe(1)
  await expect(latest).not.toContainText('file_path')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'ticker-image.png') })
  // 再点当前一步：收回一行
  await latest.locator('> .activity-line').click()
  await expect(latest.locator('.activity-evidence')).toHaveCount(0)
  // 新一句旁白到了：旁白换成新的，步骤清空
  task.events.push(progress(task, { Kind: 'text', Detail: '构建通过了，开一下页面看看。' }))
  task.updated_at = time(task.events.length)
  await expect(lite.locator('.activity-text')).toContainText('构建通过了', { timeout: 10000 })
  await expect(lite.locator('.activity-text')).toHaveCount(1)
  await expect(lite.locator('.activity-tool')).toHaveCount(0)
})

test('连着几步同一个动作不合并：精简态只有当前一步，全部列表里每步一行', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 })
  // 三步都是读同一个文件
  const task = fixture([['先看看。', 1]])
  for (const id of ['r2', 'r3']) {
    task.events.push(progress(task, { Kind: 'tool_use', Tool: 'Read', ToolUseID: id, Detail: JSON.stringify({ file_path: '/w/SKILL.md' }) }))
    task.events.push(progress(task, { Kind: 'tool_result', Tool: 'Read', ToolUseID: id, Detail: '# skill' }))
  }
  task.events.push(progress(task, { Kind: 'tool_use', Tool: 'Read', ToolUseID: 'r4', Detail: JSON.stringify({ file_path: '/w/SKILL.md' }) }))
  task.updated_at = time(task.events.length)
  await open(page, task)
  const activity = page.locator('.task-activity')
  await expect(activity.locator('.activity-head')).toContainText('第 4 步')
  const lite = activity.locator('.activity-lite')
  await expect(lite.locator('.activity-tool')).toHaveCount(1)
  await expect(lite.locator('.activity-tool')).toContainText('SKILL.md')
  await expect(lite).not.toContainText('×')
  await activity.locator('.activity-head').click()
  const body = activity.locator('.activity-body')
  // 这一段的步骤先收成一行「4 步操作」，点开才一行一步
  await expect(body.locator('.activity-fold')).toHaveCount(1)
  await expect(body.locator('.activity-fold .activity-verb')).toHaveText('4 步操作')
  await expect(body.locator('.activity-tool')).toHaveCount(0)
  await body.locator('.activity-fold > .activity-line').click()
  await expect(body.locator('.activity-tool')).toHaveCount(4)
  await expect(body.locator('.activity-tool').filter({ hasText: 'SKILL.md' })).toHaveCount(3)
  await expect(body).not.toContainText('×')
})

test('点开头部看到全部执行：旁白和每一步按顺序平铺；再点收回精简态', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 })
  await open(page, fixture(six))
  const activity = page.locator('.task-activity')
  await activity.locator('.activity-head').click()
  await expect(activity.locator('.activity-head')).toHaveAttribute('aria-expanded', 'true')
  await expect(activity.locator('.activity-lite')).toHaveCount(0)
  const body = activity.locator('.activity-body')
  await expect(body.locator('.activity-text')).toHaveCount(6)
  // 每段旁白下面的步骤收成一行「N 步操作」，默认都折着；有没成功的标出来，运行中的那段写正在做哪一步
  const folds = body.locator('.activity-fold')
  await expect(folds).toHaveCount(6)
  await expect(body.locator('.activity-tool')).toHaveCount(0)
  await expect(folds.nth(0).locator('.activity-verb')).toHaveText('3 步操作')
  await expect(folds.nth(2).locator('.activity-tag.is-warn')).toHaveText('1 步没成功')
  await expect(folds.last()).toHaveClass(/is-running/)
  await expect(folds.last().locator('.activity-meta')).toContainText('file17.go')
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'ticker-open.png') })
  // 点一段展开它自己的步骤，别的段不动；再点收回
  await folds.last().locator('> .activity-line').click()
  await expect(body.locator('.activity-tool')).toHaveCount(3)
  await expect(body.locator('.activity-tool.is-running')).toHaveCount(1)
  await expect(body.locator('.activity-tool').last()).toContainText('file17.go')
  await folds.nth(2).locator('> .activity-line').click()
  await expect(body.locator('.activity-tool')).toHaveCount(6)
  await expect(body.locator('.activity-tool.is-error')).toHaveCount(1)
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'ticker-open-fold.png') })
  await folds.nth(2).locator('> .activity-line').click()
  await expect(body.locator('.activity-tool')).toHaveCount(3)
  await activity.locator('.activity-head').click()
  await expect(activity.locator('.activity-body')).toHaveCount(0)
  await expect(activity.locator('.activity-lite > .activity-tool')).toHaveCount(1)
  await expect(activity.locator('.activity-lite .activity-tool')).toHaveCount(1)
})

test('做完后收成一行，点头部逐级：先最后一段旁白 + 最后一步，再全部，再收回', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 })
  await open(page, fixture(six, false))
  const activity = page.locator('.task-activity')
  await expect(activity.locator('.activity-primary')).toHaveText('已完成 17 步操作')
  await expect(activity.locator('.activity-lite')).toHaveCount(0)
  await expect(activity.locator('.activity-body')).toHaveCount(0)
  // 第一下：精简态，最后一步可点开看内容
  await activity.locator('.activity-head').click()
  const lite = activity.locator('.activity-lite')
  await expect(lite.locator('.activity-text')).toHaveCount(1)
  await expect(lite.locator('.activity-text')).toContainText('接上服务端的群接口')
  await expect(lite.locator('.activity-tool')).toHaveCount(1)
  await expect(lite.locator('.activity-tool')).toContainText('file17.go')
  await lite.locator('.activity-tool > .activity-line').click()
  await expect(lite.locator('.activity-tool .activity-code')).toContainText('package main')
  await expect(lite.locator('.activity-tool')).toHaveCount(1)
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'ticker-done-lite.png') })
  // 第二下：全部
  await activity.locator('.activity-head').click()
  await expect(activity.locator('.activity-lite')).toHaveCount(0)
  const body = activity.locator('.activity-body')
  await expect(body.locator('.activity-text')).toHaveCount(6)
  await expect(body.locator('.activity-fold')).toHaveCount(6)
  await expect(body.locator('.activity-tool')).toHaveCount(0)
  await body.locator('.activity-fold', { has: page.locator('.activity-tag.is-warn') }).locator('> .activity-line').click()
  await expect(body.locator('.activity-tool')).toHaveCount(3)
  await body.locator('.activity-tool.is-error .activity-line').click()
  await expect(body.locator('.activity-tool.is-error .activity-command')).toContainText('$ go test ./...')
  await expect(body.locator('.activity-tool.is-error .activity-evidence pre').last()).toHaveText('exit 1')
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'ticker-done.png') })
  // 第三下：收回一行
  await activity.locator('.activity-head').click()
  await expect(activity.locator('.activity-body')).toHaveCount(0)
  await expect(activity.locator('.activity-lite')).toHaveCount(0)
})

test('悬停「结果」后往下移到清单上，清单不消失', async ({ page }) => {
  const task = fixture([['做完了。', 1]]) as Task & Record<string, unknown>
  task.status = 'paused'
  task.plan = [{ id: 'a', name: '给出原型图', status: 'completed' }] as Task['plan']
  task.plan_state = 'done'
  task.outputs = [{ id: 'o1', title: '过程折叠原型图', type: 'file', path: 'a.png', node_id: 'a' }, { id: 'o2', title: '过程折叠原型网页', type: 'file', path: 'a.html', node_id: 'a' }] as Task['outputs']
  await open(page, task)
  const button = page.locator('.progress-graph-results')
  await button.hover()
  const list = page.locator('.progress-graph-body .is-results')
  await expect(list).toBeVisible()
  const from = (await button.boundingBox())!, to = (await list.locator('.task-output').first().boundingBox())!
  // 从按钮正下方往下、再往左移到第一项，途经岛的下边沿
  await page.mouse.move(from.x + from.width / 2, from.y + from.height + 6, { steps: 4 })
  await page.mouse.move(to.x + to.width / 2, to.y + to.height / 2, { steps: 8 })
  await expect(list).toBeVisible()
  await expect(list).toContainText('过程折叠原型网页')
})

test('进度图：同一列多项时名字都在自己正下方、不出浮层', async ({ page }) => {
  const task = fixture([['做着。', 1]]) as Task & Record<string, unknown>
  task.plan = [
    { id: 'p', name: '给出过程折叠原型图', status: 'completed', depends_on: [] },
    { id: 'a', name: '去掉代码变更卡片', status: 'pending', depends_on: [] },
    { id: 'b', name: '修好结果弹层悬停', status: 'pending', depends_on: [] },
    { id: 'c', name: '去掉点通过这一步', status: 'pending', depends_on: [] },
    { id: 'f', name: '过程按段折叠', status: 'in_progress', depends_on: ['p'] },
  ] as Task['plan']
  await page.setViewportSize({ width: 1280, height: 900 })
  await open(page, task)
  await page.locator('.progress-graph-head').hover()
  const panel = page.locator('.progress-graph-body > div')
  await expect(panel.locator('svg')).toBeVisible()
  await page.waitForTimeout(400)
  const box = (await panel.boundingBox())!
  for (const label of await panel.locator('.pnode .lbl').all()) {
    const l = (await label.boundingBox())!, node = (await label.locator('xpath=..').locator('circle.node').boundingBox())!
    expect(l.x).toBeGreaterThanOrEqual(box.x)
    expect(l.x + l.width).toBeLessThanOrEqual(box.x + box.width)
    expect(l.y).toBeGreaterThan(node.y + node.height - 1)
    expect(l.y - (node.y + node.height)).toBeLessThan(20)
  }
  await panel.screenshot({ path: resolve(shots, 'graph-layout.png') })
})
