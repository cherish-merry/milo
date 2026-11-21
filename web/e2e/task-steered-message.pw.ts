import { expect, test } from '@playwright/test'
import type { Task } from '../src/task/model'

// 执行中插话留在正在进行的那段执行里：不收起、不另起一段，按 Agent 是否读到标注状态。只用 GET fixture。
const start = Date.parse('2026-11-11T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()
function fixture(): Task {
  const progress = (seq: number, Kind: string, Tool = '', ToolUseID = '', Detail = '') => ({ seq, time: time(seq), kind: 'progress', progress: { Kind, Tool, ToolUseID, Detail, Summary: '', IsError: false } })
  return {
    id: 'steer', name: 'Weekly report', goal: 'Write the weekly report', status: 'running', session: 's', created_at: time(0), updated_at: time(9), decisions: [], plan: [],
    events: [
      { seq: 1, time: time(0), kind: 'user', text: 'Write the weekly report' },
      { seq: 2, time: time(0), kind: 'started' },
      progress(3, 'tool_use', 'Read', 'r1', 'data.csv'),
      progress(4, 'tool_result', 'Read', 'r1', 'ok'),
      { seq: 5, time: time(5), kind: 'user', text: 'Add year-over-year numbers', steered: true },
      { seq: 6, time: time(6), kind: 'steer_read', ref: 5 },
      progress(7, 'tool_use', 'Bash', 'b1', 'python yoy.py'),
      { seq: 8, time: time(8), kind: 'user', text: 'Also add a chart', steered: true },
    ],
  } as Task
}

test('a message sent during a run stays inside that run', async ({ page }) => {
  const task = fixture()
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.clock.setFixedTime(new Date(start + 10_000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'en'); localStorage.setItem('milo.task.selected', 'steer') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) return route.fulfill({ json: { task, active: task.status === 'running' } })
    }
    await route.fulfill({ status: 501, json: { error: 'Blocked by isolated browser fixture' } })
  })
  await page.goto('/')
  const chat = page.locator('.task-chat')
  const activity = chat.locator('.task-activity')
  await expect(activity).toHaveCount(1)
  await expect(activity.locator('.activity-head')).toHaveClass(/is-running/)
  // 运行中是精简态：完整列表没开，但当前旁白之后的插话就在精简态里，发出去的话看得见。
  await expect(activity.locator('.activity-head')).toHaveAttribute('aria-expanded', 'false')
  await expect(activity.locator('.activity-lite > .activity-tool')).toContainText('Run command')
  await expect(activity.locator('.activity-lite .activity-tool')).toHaveCount(1)
  const steered = activity.locator('.activity-lite .activity-steered')
  await expect(steered).toHaveCount(2)
  await expect(steered.nth(0)).toContainText('Add year-over-year numbers')
  await expect(steered.nth(0)).toContainText('Delivered to this run')
  await expect(steered.nth(1)).toContainText('Waiting for the agent')
  // 插话不再作为对话里的独立气泡出现在执行过程外面。
  await expect(chat.locator('.message-list > .user-message')).toHaveCount(1)
  // 输入框：执行中空着时只有停止；有内容时只有插话发送（信息色），不和停止并排。
  const stop = page.getByRole('button', { name: 'Stop', exact: true }), steer = page.getByRole('button', { name: 'Send to the running agent', exact: true })
  await expect(stop).toBeVisible()
  await expect(steer).toHaveCount(0)
  await page.getByRole('textbox').fill('One more thing')
  await expect(steer).toBeVisible()
  await expect(steer).toHaveClass(/is-steer/)
  // 浅色主题信息色 #0369a1，区别于普通发送的主题紫。
  await expect(steer).toHaveCSS('background-color', 'rgb(3, 105, 161)')
  await expect(stop).toHaveCount(0)
  await page.screenshot({ path: '/tmp/steer-composer.png' })
  await page.getByRole('textbox').fill('')
  await expect(stop).toBeVisible()

  // 这一轮结束：仍是一段执行，收起后头部提示含插话。
  task.status = 'completed'
  task.events.push({ seq: 9, time: time(9), kind: 'steer_read', ref: 8 }, { seq: 10, time: time(10), kind: 'proposal', text: 'Report ready with YoY and a chart.' }, { seq: 11, time: time(10), kind: 'completed' })
  await expect(chat.locator('.assistant-message')).toContainText('Report ready')
  await expect(activity).toHaveCount(1)
  await expect(activity.locator('.activity-head')).toHaveAttribute('aria-expanded', 'false')
  await expect(activity.locator('.activity-head')).toContainText('2 messages from you')
  await activity.locator('.activity-head').click()
  await expect(activity.locator('.activity-steered small.is-read')).toHaveCount(2)
  expect(errors).toEqual([])
})
