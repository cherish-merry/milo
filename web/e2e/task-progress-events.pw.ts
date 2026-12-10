import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task, TaskEvent } from '../src/task/model'

// 进度条按事件分卡片：接着聊同一件事还是那一张，换了一件才有新的；上下按钮切换，结果各归各的。
// 只用桩数据，不连后端。
const shots = resolve(process.cwd(), 'test-results/progress-events')
const start = Date.parse('2026-12-01T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()

type Item = { id: string; name: string; event?: string; event_note?: string; round?: number; touched?: number; started_at?: string; finished_at?: string; status?: string; depends_on?: string[]; result?: { delivered?: string; needs_you?: string } }
function fixture(plan: Item[], rounds: number): Task {
  const events: TaskEvent[] = []
  for (let i = 0; i < rounds; i++) {
    events.push({ seq: events.length + 1, kind: 'user', text: `第 ${i + 1} 句话`, time: time(events.length * 60) })
    events.push({ seq: events.length + 1, kind: 'started', time: time(events.length * 60) })
  }
  return { id: 'events', name: '番茄钟', goal: '番茄钟', status: 'paused', session: 's', rounds, created_at: time(0), updated_at: time(events.length * 60), events, plan: plan.map(item => ({ depends_on: [], status: 'completed', ...item })) } as unknown as Task
}
async function open(page: Page, task: Task, active = false) {
  await page.clock.setFixedTime(new Date(start + task.events.length * 60 * 1000 + 5000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'events') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) return route.fulfill({ json: { task, active } })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto('/')
  await expect(page.locator('.progress-graph-head')).toBeVisible()
}
const title = (page: Page) => page.locator('.progress-graph-title')
const meta = (page: Page) => page.locator('.progress-graph-meta')
const count = (page: Page) => page.locator('.progress-graph-results .count')
const nodes = (page: Page) => page.locator('.progress-graph-card .pnode:not(.is-result)')
const previous = (page: Page) => page.getByRole('button', { name: '上一件事' })
const next = (page: Page) => page.getByRole('button', { name: '下一件事' })

// 五句话：做番茄钟、改按钮、加声音，然后写说明书、再改说明书。
const clock = '番茄钟网页', guide = '给妈妈的说明书'
const plan: Item[] = [
  { id: 'page', name: '做出番茄钟', event: clock, round: 1 },
  { id: 'button', name: '按钮放大', event: clock, round: 2 },
  { id: 'sound', name: '到点响一声', event: clock, round: 3, event_note: '能用了，到点会响' },
  { id: 'guide', name: '写一页说明', event: guide, round: 4, event_note: '一页纸，她能看懂' },
]
// 网页改过三版（第 1、2、3 句），说明书两版（第 4、5 句，第 5 句没动清单）。
function withFiles(task: Task) {
  const file = (id: string, name: string, rounds: number[], node_id: string) => {
    const artifacts = rounds.map((round, i) => ({ id: `${id}${i}`, output_id: id, name, sha256: `${id}${i}`, size: 1000, evidence_id: 'e', created_at: time(round * 100), round }))
    task.artifacts = [...task.artifacts || [], ...artifacts]
    task.outputs = [...task.outputs || [], { id, type: 'file', title: name, node_id, artifact_id: artifacts.at(-1)!.id, size: 1000, versions: artifacts.map(a => ({ artifact_id: a.id, size: a.size, created_at: a.created_at, round: a.round })) }]
  }
  file('html', '番茄钟.html', [1, 2, 3], 'page')
  file('doc', '说明书.md', [4, 5], 'guide')
  return task
}

test('追问、返工还是同一件事；换了一件才有第二张。切换时名字、现状、结果、图一起换', async ({ page }) => {
  await open(page, withFiles(fixture(plan, 5)))
  await expect(title(page)).toHaveText(guide)
  await expect(meta(page)).toHaveText('一页纸，她能看懂')
  await expect(count(page)).toHaveText('1')
  await expect(next(page)).toBeDisabled()
  await expect(page.locator('.progress-graph-head')).not.toContainText(/轮|\d+\/\d+/)
  const x = (await previous(page).boundingBox())!.x
  await previous(page).click()
  await expect(title(page)).toHaveText(clock)
  await expect(meta(page)).toHaveText('能用了，到点会响')
  await expect(count(page)).toHaveText('1')
  await expect(previous(page)).toBeDisabled()
  // 收着切不展开，按钮也不移位。
  await expect(page.locator('.progress-graph-head')).toHaveAttribute('aria-expanded', 'false')
  expect(Math.abs((await previous(page).boundingBox())!.x - x)).toBeLessThan(1)
  await title(page).click()
  // 图里只有最近这次做的，更早做完的收起来。
  await expect(nodes(page)).toHaveCount(1)
  await expect(nodes(page)).toContainText('到点响一声')
  // 卡片里只有流程图：现状在岛上，文件从「结果」进。停在节点上时岛上换成它的说明。
  await expect(page.locator('.progress-graph-body')).not.toContainText(/能用了，到点会响|番茄钟\.html/)
  await page.locator('.pnode', { hasText: '到点响一声' }).hover()
  await expect(meta(page)).toContainText('到点响一声')
  await title(page).hover()
  await expect(meta(page)).toHaveText('能用了，到点会响')
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'previous-event.png') })
  await next(page).click()
  await expect(nodes(page)).toHaveCount(1)
})

test('看结果时切换还是看结果；那件事没有文件就写明没有', async ({ page }) => {
  const task = withFiles(fixture(plan, 5))
  task.outputs = task.outputs!.filter(output => output.id === 'doc')
  await open(page, task)
  await page.locator('.progress-graph-results').click()
  await expect(page.locator('.progress-graph-body .task-output')).toHaveCount(1)
  await previous(page).click()
  await expect(count(page)).toHaveText('0')
  await expect(page.locator('.progress-graph-empty')).toHaveText('这件事没有文件')
})

test('一份文件只算在最后改它的那件事里，不跟着累加', async ({ page }) => {
  const task = withFiles(fixture(plan, 5))
  // 第 5 句又改了网页：它跟着走到说明书那件，番茄钟那件不再列它。
  const html = task.outputs!.find(output => output.id === 'html')!
  task.artifacts!.push({ id: 'html9', output_id: 'html', name: '番茄钟.html', sha256: 'h9', size: 1, evidence_id: 'e', created_at: time(500), round: 5 })
  html.artifact_id = 'html9'; html.versions!.push({ artifact_id: 'html9', size: 1, created_at: time(500), round: 5 })
  await open(page, task)
  await expect(count(page)).toHaveText('2')
  await previous(page).click()
  await expect(count(page)).toHaveText('0')
})

test('又回头做以前那件：它重新成为当前这件，不多出新的一张', async ({ page }) => {
  const reopened = plan.map(item => item.id === 'page' ? { ...item, status: 'in_progress', touched: 6 } : item)
  await open(page, fixture(reopened, 6), true)
  await expect(title(page)).toHaveText(clock)
  await expect(meta(page)).toContainText('做出番茄钟')
  await expect(page.locator('.progress-graph')).toHaveClass(/is-active/)
  await previous(page).click()
  await expect(title(page)).toHaveText(guide)
  await expect(previous(page)).toBeDisabled()
})

test('在跑但还没动清单：还是当前这件，显示在处理；停在以前那件时来了新消息就回到当前', async ({ page }) => {
  const task = fixture(plan, 5)
  await open(page, task, true)
  await expect(title(page)).toHaveText(guide)
  await expect(meta(page)).toContainText('正在处理你说的')
  await previous(page).click()
  await expect(title(page)).toHaveText(clock)
  task.rounds = 6
  task.events = [...task.events, { seq: task.events.length + 1, kind: 'user', text: '再改改', time: time(900) } as TaskEvent]
  await page.clock.runFor(8000)
  await expect(title(page)).toHaveText(guide)
})

test('以前没回应的「等你」留在自己那件事里，能不做了，也能恢复', async ({ page }) => {
  const task = fixture([...plan.slice(0, 3), { id: 'push', name: '手机提醒', event: clock, round: 3, status: 'blocked', result: { needs_you: '缺推送账号' } }, plan[3]], 5)
  await open(page, task)
  await page.route(`**/api/tasks/${task.id}/manage`, async route => {
    const body = route.request().postDataJSON() as { action: string; item_id: string }, item = task.plan.find(m => m.id === body.item_id)!
    if (body.action === 'dismiss_item') Object.assign(item, { dismissed: item.status, status: 'not_applicable' })
    else { item.status = item.dismissed!; delete item.dismissed }
    task.plan = [...task.plan]
    await route.fulfill({ json: { task, active: false } })
  })
  await expect(page.locator('.progress-graph')).toHaveClass(/is-done/)
  await previous(page).click()
  await expect(page.locator('.progress-graph')).toHaveClass(/is-wait/)
  await title(page).click()
  await expect(page.locator('.progress-graph-need')).toContainText('缺推送账号')
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'waiting.png') })
  await page.getByRole('button', { name: '不做了' }).click()
  const node = page.locator('.pnode', { hasText: '手机提醒' })
  await expect(node).toHaveClass(/is-dropped/)
  await expect(title(page)).toHaveText(clock)
  await node.hover()
  await page.getByRole('button', { name: '恢复「手机提醒」' }).click()
  await expect(node).toHaveClass(/is-wait/)
})

test('旧任务没归过事件时用清单项的名字，不写第几轮', async ({ page }) => {
  await open(page, fixture([{ id: 'old', name: '调研做法', round: 1 }, { ...plan[0], round: 2 }], 2))
  await previous(page).click()
  await expect(title(page)).toHaveText('调研做法')
})

test('刚收到追问：上次做完的收起来，「结果」熄灭；返工是原来那一步重新点亮，做完再亮', async ({ page }) => {
  const result = page.locator('.progress-graph-card .pnode.is-result')
  const task = fixture(plan.slice(0, 3), 4)
  await open(page, task, true)
  await title(page).click()
  await expect(nodes(page)).toHaveCount(1)
  await expect(nodes(page)).toContainText('处理中')
  await expect(nodes(page)).toHaveClass(/is-active/)
  await expect(result).not.toHaveClass(/is-done/)
  task.plan = task.plan.map(m => m.id === 'button' ? { ...m, status: 'in_progress', touched: 4 } : m)
  await page.clock.runFor(8000)
  await expect(nodes(page)).toHaveCount(1)
  await expect(nodes(page)).toContainText('按钮放大')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'rework.png') })
})

test('没写先后的按实际时间接起来，同时做的才并排，连线不压名字', async ({ page }) => {
  const at = (from: number, to?: number) => ({ started_at: time(from), finished_at: to === undefined ? undefined : time(to) })
  await open(page, fixture([
    { id: 'a', name: '查清楚现在的做法', event: clock, round: 1, ...at(0, 10) },
    { id: 'b', name: '改好网页的大按钮', event: clock, round: 1, ...at(10, 40) },
    { id: 'c', name: '同时录一段提示音', event: clock, round: 1, ...at(20, 30) },
    { id: 'd', name: '合到一起再试一遍', event: clock, round: 1, ...at(40, 50) },
  ], 1))
  await title(page).click()
  const x = async (name: string) => (await page.locator('.pnode', { hasText: name }).locator('circle.node').boundingBox())!.x
  const [a, b, c, d] = [await x('查清楚'), await x('大按钮'), await x('提示音'), await x('合到一起')]
  expect(a).toBeLessThan(b); expect(Math.abs(b - c)).toBeLessThan(1); expect(c).toBeLessThan(d)
  await expect(page.locator('.progress-graph .edge')).toHaveCount(5)
  // 每条连线上取点，都不落在任何名字的范围里。
  const hits = await page.locator('.progress-graph-card svg').evaluate((svg: SVGSVGElement) => {
    const labels = [...svg.querySelectorAll<SVGTextElement>('.lbl')].map(el => el.getBoundingClientRect())
    return [...svg.querySelectorAll<SVGPathElement>('.edge')].flatMap(path => Array.from({ length: 101 }, (_, i) => { const p = path.getPointAtLength(path.getTotalLength() * i / 100).matrixTransform(path.getScreenCTM()!); return labels.some(r => p.x > r.left && p.x < r.right && p.y > r.top && p.y < r.bottom) })).filter(Boolean).length
  })
  expect(hits).toBe(0)
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'order.png') })
})

test('只有一件事时没有切换按钮', async ({ page }) => {
  await open(page, fixture(plan.slice(0, 3), 3))
  await expect(title(page)).toHaveText(clock)
  await expect(page.locator('.progress-graph-switch')).toHaveCount(0)
})
