import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task, TaskEvent, TaskTodo } from '../src/task/model'

// 进度岛跟着 Agent 自带的待办走：「[id]」标了哪一项就算那一项的子步骤；没人报时推测在做哪一项（灰色）；
// 清单写下前直接列待办。只用 GET 桩数据，不连后端。
const shots = resolve(process.cwd(), '../.milo/tasks/progress-todos')
const start = Date.parse('2026-11-23T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()

type Item = { id: string; name: string; status?: string; depends_on?: string[] }
function fixture(plan: Item[], todos?: TaskTodo[][], extra: TaskEvent[] = []): Task {
  const events: TaskEvent[] = [{ seq: 1, kind: 'user', text: '整理三月数据', time: time(0) }, { seq: 2, kind: 'started', time: time(1) }]
  const push = (event: Omit<TaskEvent, 'seq' | 'time'>) => events.push({ ...event, seq: events.length + 1, time: time(events.length * 20) } as TaskEvent)
  push({ kind: 'progress', progress: { Kind: 'tool_use', Tool: 'Read', ToolUseID: 't1', Summary: 'Read', Detail: '{"file_path":"/w/a.csv"}', IsError: false } } as TaskEvent)
  for (const list of todos || []) push({ kind: 'todos', todos: list })
  for (const event of extra) push(event)
  return { id: 'todo', name: '整理三月数据', goal: '整理三月数据', status: 'running', session: 's', created_at: time(0), updated_at: time(events.length * 20), decisions: [], events,
    plan: plan.map(item => ({ depends_on: [], status: 'pending', ...item })) } as unknown as Task
}

async function open(page: Page, task: Task) {
  await page.clock.setFixedTime(new Date(start + task.events.length * 20 * 1000 + 5000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'todo') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) return route.fulfill({ json: { task, active: true } })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto('/')
  await expect(page.locator('.progress-graph-head')).toBeVisible()
}

const plan: Item[] = [{ id: 'overview', name: '出概况表' }, { id: 'cause', name: '查下滑原因', depends_on: ['overview'] }, { id: 'report', name: '写成周报', depends_on: ['cause'] }]

test('标了某一项的待办算那一项的子步骤：没标开始也当它在做，头部写正在做的那条；跨项的不计入', async ({ page }) => {
  await open(page, fixture(plan, [[
    { id: '1', text: '[overview] 读三月数据', status: 'completed' },
    { id: '2', text: '[Overview] 按区域汇总', status: 'in_progress' },
    { id: '3', text: '[overview,cause] 对比二月', status: 'pending' },
    { id: '4', text: '[cause] 看退款明细', status: 'pending' },
  ]]))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('出概况表')
  await expect(head.locator('.progress-graph-meta')).toContainText('按区域汇总')
  await head.hover()
  const overview = page.locator('.pnode', { hasText: '出概况表' })
  await expect(overview).toHaveClass(/is-active/)
  await expect(overview).not.toHaveClass(/is-guess/)
  await expect(overview.locator('.sub')).toHaveText('1/2')
  await expect(page.locator('.pnode', { hasText: '查下滑原因' })).toHaveClass(/is-queued/)
  await expect(page.locator('.progress-graph-meta')).toContainText('按区域汇总')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'todo-active.png') })
})

test('Agent 在 task.json 里写过子步骤却不更新：以待办的勾选为准', async ({ page }) => {
  const task = fixture([{ ...plan[0], status: 'in_progress' }, plan[1], plan[2]], [[
    { id: '1', text: '[overview] 读三月数据', status: 'completed' },
    { id: '2', text: '[overview] 按区域汇总', status: 'completed' },
    { id: '3', text: '[overview] 写结论', status: 'in_progress' },
  ]])
  ;(task.plan[0] as { steps?: { total: number; done: number } }).steps = { total: 3, done: 0 }
  await open(page, task)
  await expect(page.locator('.progress-graph-meta')).toContainText('写结论')
  await page.locator('.progress-graph-head').hover()
  await expect(page.locator('.pnode', { hasText: '出概况表' }).locator('.sub')).toHaveText('2/3')
})

test('一项的待办全勾完、Agent 还没标完成：显示做完待验收', async ({ page }) => {
  await open(page, fixture(plan, [[
    { id: '1', text: '[overview] 读三月数据', status: 'completed' },
    { id: '2', text: '[overview] 按区域汇总', status: 'completed' },
    { id: '3', text: '[cause] 看退款明细', status: 'pending' },
  ]]))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('出概况表')
  await head.hover()
  await expect(page.locator('.pnode', { hasText: '出概况表' })).toHaveClass(/is-review/)
  await expect(page.locator('.pnode', { hasText: '出概况表' }).locator('.sub')).toHaveText('2/2')
})

test('Agent 什么都没报：推测第一个能开始的项在做，灰色；依赖没做完的不推测', async ({ page }) => {
  await open(page, fixture([{ ...plan[0], status: 'completed' }, plan[1], plan[2]]))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('出概况表')
  await head.hover()
  await expect(page.locator('.pnode', { hasText: '查下滑原因' })).toHaveClass(/is-guess/)
  await expect(page.locator('.pnode', { hasText: '写成周报' })).toHaveClass(/is-queued/)
  await page.locator('.pnode', { hasText: '查下滑原因' }).hover()
  await expect(page.locator('.progress-graph-meta')).toContainText('按顺序推测')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'guess.png') })
})

test('Agent 标了开始就不再推测；用时从 Milo 记下的开始时间算', async ({ page }) => {
  await open(page, fixture([{ ...plan[0], status: 'in_progress' }, plan[1], plan[2]], undefined, [{ kind: 'item_started', node_id: 'overview' } as TaskEvent]))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('出概况表')
  await head.hover()
  await expect(page.locator('.pnode.is-guess')).toHaveCount(0)
  await page.locator('.pnode', { hasText: '出概况表' }).hover()
  await expect(page.locator('.progress-graph-meta')).toContainText('在做 不到 1 分钟')
})

test('清单还没写：岛上按待办报进度，展开是待办列表；先写的标注不显示', async ({ page }) => {
  await open(page, fixture([], [
    [{ id: '1', text: '[overview] 读三月数据', status: 'in_progress' }, { id: '2', text: '按区域汇总', status: 'pending' }, { id: '3', text: '写结论', status: 'pending' }],
    [{ id: '1', text: '[overview] 读三月数据', status: 'completed' }, { id: '2', text: '[overview,cause] 按区域汇总', status: 'in_progress' }, { id: '3', text: '[说明] 写结论', status: 'pending' }],
  ]))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('在做')
  await expect(head.locator('.progress-graph-meta')).toContainText('1/3 · 按区域汇总')
  await head.hover()
  const list = page.locator('.progress-graph-todos li')
  await expect(list).toHaveCount(3)
  await expect(list.nth(0)).toHaveClass(/is-completed/)
  await expect(list.nth(0)).toHaveText('读三月数据')
  await expect(list.nth(1)).toHaveClass(/is-in_progress/)
  await expect(list.nth(1)).toHaveText('按区域汇总')
  // 不像 id 列表的方括号是正文，照常显示。
  await expect(list.nth(2)).toHaveText('[说明] 写结论')
  await expect(page.locator('.progress-graph svg')).toHaveCount(0)
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'no-list.png') })
})

test('头部放不下时先省略说明，标题保持完整', async ({ page }) => {
  await open(page, fixture([{ id: 'overview', name: '交付组件分析报告', status: 'in_progress' }], [[
    { id: '1', text: '[overview] 通读三个组件文件', status: 'completed' },
    { id: '2', text: '[overview] 评估目录结构与引用关系，对照职责、复杂度与调用边界', status: 'in_progress' },
    { id: '3', text: '[overview] 写成 Markdown 并通读验收', status: 'pending' },
  ]]))
  const title = page.locator('.progress-graph-title')
  await expect(title).toHaveText('交付组件分析报告')
  expect(await title.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
  await page.locator('.progress-graph').screenshot({ path: resolve(shots, 'head-narrow.png') })
})
