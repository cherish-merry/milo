import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task, TaskEvent } from '../src/task/model'

// 聊了好几轮的任务：进度图只画最近一轮新加的项和以前没做完的项，以前各轮各是一张图，在浮层里往上滚着看。
// 只用 GET 桩数据，不连后端。
const shots = resolve(process.cwd(), '../.milo/tasks/progress-rounds')
const start = Date.parse('2026-12-01T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()

type Item = { id: string; name: string; round?: number; status?: string; depends_on?: string[]; result?: { delivered: string } }
function fixture(plan: Item[], asks: string[]): Task {
  const events: TaskEvent[] = []
  for (const ask of asks) {
    events.push({ seq: events.length + 1, kind: 'user', text: ask, time: time(events.length * 60) })
    events.push({ seq: events.length + 1, kind: 'started', time: time(events.length * 60) })
  }
  return { id: 'rounds', name: '上线 Milo Cloud', goal: asks[0], status: 'running', session: 's', rounds: asks.length, created_at: time(0), updated_at: time(events.length * 60), decisions: [], events,
    plan: plan.map(item => ({ depends_on: [], status: 'pending', ...item })) } as unknown as Task
}

async function open(page: Page, task: Task) {
  await page.clock.setFixedTime(new Date(start + task.events.length * 60 * 1000 + 5000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'rounds') })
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

const done = (id: string, name: string, round: number, depends_on: string[] = []): Item => ({ id, name, round, depends_on, status: 'completed', result: { delivered: `${name}，已验收。` } })
const long: Item[] = [
  done('explain', '讲清自动更新机制', 1), done('steps', '列出启用自动更新的步骤', 1, ['explain']), done('key', '生成更新签名密钥', 1),
  done('pack', '打出带自动更新的安装包', 2, ['key']), done('commit', '把代码提交到本地主分支', 2, ['pack']), { id: 'notarize', name: '给安装包做公证', round: 2, status: 'blocked', depends_on: ['pack'] },
  done('backup', '加上自动备份和恢复脚本', 3), done('cloud', '上线美服 Milo Cloud', 3), done('hourly', '线上每小时自动备份', 3, ['backup', 'cloud']),
  done('site', '官网下载改为去 GitHub', 4), { id: 'hero', name: '精简官网首屏', round: 4, status: 'in_progress', depends_on: ['site'] }, { id: 'visual', name: '重做官网视觉', round: 4, depends_on: ['hero'] },
]
const asks = ['讲一下自动更新怎么做', '打一版带自动更新的安装包', '把 Milo Cloud 上线到美服，并加备份', '官网下载改成去 GitHub，再精简首屏']

test('展开停在当前这一轮：这张图里只有最近一轮和以前没做完的项，头部只数这些；没有「此前」节点', async ({ page }) => {
  await open(page, fixture(long, asks))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-right')).toContainText('本轮 1/4')
  await head.hover()
  const current = page.locator('.progress-graph-round.is-current')
  await expect(current.locator('.pnode:not(.is-result)')).toHaveCount(4)
  await expect(current.locator('.pnode', { hasText: '精简官网首屏' })).toHaveClass(/is-active/)
  await expect(current.locator('.pnode', { hasText: '给安装包做公证' })).toHaveClass(/is-wait/)
  await expect(page.locator('.pnode', { hasText: '此前' })).toHaveCount(0)
  await expect(current).toBeInViewport({ ratio: 0.9 })
  const atBottom = await page.locator('.progress-graph-rounds').evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight < 2 && el.scrollHeight > el.clientHeight)
  expect(atBottom).toBe(true)
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'rounds-current.png') })
})

test('往上滚是以前各轮，一轮一张图，从旧到新排，写着那一轮用户说了什么', async ({ page }) => {
  await open(page, fixture(long, asks))
  await page.locator('.progress-graph-head').click()
  const rounds = page.locator('.progress-graph-round')
  await expect(rounds).toHaveCount(4)
  await expect(rounds.nth(0).locator('h4')).toContainText('第 1 轮')
  await expect(rounds.nth(0).locator('h4')).toContainText('讲一下自动更新怎么做')
  await expect(rounds.nth(0).locator('.pnode:not(.is-result)')).toHaveCount(3)
  await expect(rounds.nth(1).locator('.pnode:not(.is-result)')).toHaveCount(2)
  await expect(rounds.nth(2).locator('.pnode.is-result')).toHaveClass(/is-done/)
  await expect(rounds.nth(0)).not.toBeInViewport()
  await page.locator('.progress-graph-rounds').hover()
  await page.mouse.wheel(0, -170)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'rounds-scrolled-up.png') })
  await page.mouse.wheel(0, -2000)
  await expect(rounds.nth(0)).toBeInViewport()
  await rounds.nth(0).locator('.pnode', { hasText: '讲清自动更新机制' }).hover()
  await expect(page.locator('.progress-graph-caption')).toContainText('讲清自动更新机制，已验收。')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'rounds-top.png') })
})

test('只有一轮、或旧任务没有轮次时照旧只有一张图', async ({ page }) => {
  // 旧任务：清单项没有轮次，任务也没有轮次计数。
  const task = fixture(long.slice(0, 3).map(item => ({ ...item, round: undefined })), asks.slice(0, 1))
  delete task.rounds
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-right')).toContainText('3/3')
  await expect(head.locator('.progress-graph-right')).not.toContainText('本轮')
  await head.hover()
  await expect(page.locator('.pnode:not(.is-result)')).toHaveCount(3)
  await expect(page.locator('.progress-graph-rounds')).toHaveCount(0)
})

test('上一轮都做完后又来一条消息、这一轮还没加清单项：进度条换成这一轮，不再写上一轮的几分之几；上一轮的图在上面', async ({ page }) => {
  const task = fixture(long.slice(0, 3), asks.slice(0, 2))
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('在做')
  await expect(head.locator('.progress-graph-right')).not.toContainText('3/3')
  await head.hover()
  await expect(page.locator('.progress-graph-round.is-current .pnode:not(.is-result)')).toHaveCount(0)
  await expect(page.locator('.progress-graph-round').first().locator('.pnode:not(.is-result)')).toHaveCount(3)
  await expect(page.locator('.progress-graph-caption')).toContainText('这一轮没加新清单项')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'new-round-no-items.png') })
})

test('这一轮没加清单项但 Agent 列了待办：当前这一轮是待办，上一轮的图在上面', async ({ page }) => {
  const task = fixture(long.slice(0, 3), asks.slice(0, 2))
  task.events.push({ seq: task.events.length + 1, kind: 'todos', time: time(task.events.length * 60), todos: [{ id: '1', text: '改对比表里的旧说法', status: 'in_progress' }, { id: '2', text: '重读一遍报告', status: 'pending' }] } as TaskEvent)
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-meta')).toContainText('改对比表里的旧说法')
  await head.hover()
  await expect(page.locator('.progress-graph-round.is-current .progress-graph-todos li')).toHaveCount(2)
  await expect(page.locator('.progress-graph-round').first().locator('.pnode:not(.is-result)')).toHaveCount(3)
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'new-round-todos.png') })
})
