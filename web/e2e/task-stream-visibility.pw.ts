import { expect, test, type Page } from '@playwright/test'
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import type { Task, TaskEvent } from '../src/task/model'

// 事件流按页面可见性管理、加载请求有时限。只用 GET 桩数据，不连后端；事件流由用例里起的一个小服务提供。
const start = Date.parse('2026-11-20T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()
const taskID = 'vis'
// 与 src/task/taskStream.ts 的 HIDDEN_GRACE_MS 一致：页面隐藏多久后断开事件流。
const HIDDEN_GRACE_MS = 30_000

function fixture(): Task {
  const events: TaskEvent[] = [
    { seq: 1, kind: 'user', text: '看一下页面可见性', time: time(0) },
    { seq: 2, kind: 'started', time: time(0) },
    { seq: 3, kind: 'progress', time: time(1), progress: { Kind: 'text', Detail: '先看看。', Summary: '', Tool: '', ToolUseID: '', IsError: false } },
    { seq: 4, kind: 'completed', time: time(2) },
  ]
  return { id: taskID, name: '看一下页面可见性', goal: '看一下页面可见性', status: 'completed', session: 's', created_at: time(0), updated_at: time(2), decisions: [], plan: [], events } as unknown as Task
}

// 一个最小的事件流服务：连上先发 ready，然后保持连接；记下打开和关闭的次数。
function sseServer() {
  const state = { opened: 0, closed: 0, server: undefined as Server | undefined, url: '' }
  state.server = createServer((request, response) => {
    state.opened++
    response.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store', Connection: 'keep-alive' })
    response.write('retry: 2000\nevent: ready\ndata: {}\n\n')
    request.on('close', () => { state.closed++ })
  })
  return new Promise<typeof state>(resolve => state.server!.listen(0, '127.0.0.1', () => { state.url = `http://127.0.0.1:${(state.server!.address() as AddressInfo).port}/stream`; resolve(state) }))
}

async function setVisibility(page: Page, visible: boolean) {
  await page.evaluate(visible => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visible ? 'visible' : 'hidden' })
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => !visible })
    document.dispatchEvent(new Event('visibilitychange'))
  }, visible)
}

async function mock(page: Page, task: Task, stream: { url: string } | undefined, hold: { task: boolean }) {
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'vis') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (path === '/api/stream' && stream) return route.continue({ url: stream.url })
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) {
        // 挂起的请求：浏览器把它排在队列里一直不返回时的样子。
        if (hold.task) return new Promise<void>(() => {})
        return route.fulfill({ json: { task, active: false } })
      }
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
}

test('页面隐藏 30 秒后断开事件流，回到前台立刻重连并刷新任务', async ({ page }) => {
  const sse = await sseServer()
  try {
    let taskGets = 0
    page.on('request', request => { if (new URL(request.url()).pathname === `/api/tasks/${taskID}`) taskGets++ })
    await page.clock.install({ time: start })
    await mock(page, fixture(), sse, { task: false })
    await page.goto('/')
    await expect(page.locator('.task-chat .activity-text, .task-chat .assistant-message').first()).toBeVisible()
    await expect.poll(() => sse.opened).toBe(1)
    expect(sse.closed).toBe(0)
    // 隐藏不到 30 秒又回来：连接不动。
    await setVisibility(page, false)
    await page.clock.runFor(10_000)
    await setVisibility(page, true)
    await page.clock.runFor(25_000)
    expect(sse.opened).toBe(1)
    expect(sse.closed).toBe(0)
    // 隐藏满 30 秒：断开，名额让出来。
    await setVisibility(page, false)
    await page.clock.runFor(HIDDEN_GRACE_MS + 500)
    await expect.poll(() => sse.closed).toBe(1)
    // 回到前台：立刻重连；服务端 ready 之后整体刷新一次，当前任务被重新取过。
    const before = taskGets
    await setVisibility(page, true)
    await expect.poll(() => sse.opened).toBe(2)
    await expect.poll(() => taskGets).toBeGreaterThan(before)
    await expect(page.locator('.task-chat .activity-text, .task-chat .assistant-message').first()).toBeVisible()
  } finally {
    sse.server?.close()
  }
})

test('一开始就在后台的页面不建事件流，显示后才建', async ({ page }) => {
  const sse = await sseServer()
  try {
    await page.addInitScript(() => {
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => true })
    })
    await mock(page, fixture(), sse, { task: false })
    await page.goto('/')
    await page.waitForTimeout(800)
    expect(sse.opened).toBe(0)
    await setVisibility(page, true)
    await expect.poll(() => sse.opened).toBe(1)
  } finally {
    sse.server?.close()
  }
})

test('加载任务的请求 15 秒没响应就提示并自动重试', async ({ page }) => {
  const hold = { task: true }
  await page.clock.install({ time: start })
  await mock(page, fixture(), undefined, hold)
  await page.goto('/')
  const loading = page.locator('.task-loading p')
  await expect(loading).toHaveText('正在加载任务…')
  // 到 15 秒请求被中止、出现提示；没有推送时空闲轮询 1 秒后重试，这里先停在 15.5 秒，重试还没发出。
  await page.clock.runFor(15_500)
  await expect(loading).toHaveAttribute('role', 'alert')
  await expect(loading).toContainText('15 秒没有收到服务的响应')
  await expect(loading).toContainText('多个 Milo 页面')
  // 服务恢复：下一次轮询就取到了，提示消失。
  hold.task = false
  await page.clock.runFor(1_000)
  await expect(page.locator('.task-loading')).toHaveCount(0, { timeout: 10000 })
  await expect(page.locator('.task-chat .activity-text, .task-chat .assistant-message').first()).toBeVisible()
})
