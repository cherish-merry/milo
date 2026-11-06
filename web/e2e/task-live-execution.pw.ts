import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task } from '../src/task/model'

// 真实 Vite 前端，仅使用 GET fixture。 Unknown API calls fail closed; no
// request is forwarded to the backend, including unexpected writes.
const screenshots = resolve(process.cwd(), '../../attachments')
const start = Date.parse('2026-10-12T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()
function fixture(): Task {
  return {
    id: 'live-regression', name: 'Mock accessible delivery', goal: 'Build a safe sample and verify it',
    status: 'running', session: 'mock-session', created_at: time(0), updated_at: time(10), decisions: [],
    flow_reference: { flow_id: 'mock-flow', name: 'Sample delivery', version: 'pinned-v1', guidance: '{}', nodes: [
      { id: 'build', title: 'Build sample', objective: 'Implement sample', deliverable: 'Pinned accessible sample', criteria: 'Keyboard navigation works' },
      { id: 'verify', title: 'Verify sample', objective: 'Verify sample', deliverable: 'Pinned verification report', criteria: 'All sample checks pass', depends_on: ['build'] },
    ], edges: [] },
    plan: [
      { id: 'build-step', reference_node_id: 'build', summary: 'Build sample', status: 'in_progress', evidence: ['write-sample'] },
      { id: 'verify-step', reference_node_id: 'verify', summary: 'Verify sample', status: 'pending', evidence: ['check-sample'] },
    ],
    events: [{ seq: 1, kind: 'user', text: 'Build a safe sample. Mock data only.', time: time(0) }, { seq: 2, kind: 'started', time: time(0) }],
  }
}
function progress(task: Task, kind: string, detail: string, tool = '', id = '', node = 'build') {
  task.events.push({ seq: task.events.length + 1, time: time(task.events.length), kind: 'progress',
    milestone_ids: [`${node}-step`], reference_node_ids: [node],
    progress: { Kind: kind, Detail: detail, Summary: '', Tool: tool, ToolUseID: id, IsError: false } })
}
async function mock(page: Page, task: Task) {
  let polls = 0
  const unexpected: string[] = [], errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.clock.setFixedTime(new Date(start + 10_000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'en'); localStorage.setItem('milo.task.selected', 'live-regression') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) { polls++; return route.fulfill({ json: { task, active: task.status === 'running' } }) }
    }
    unexpected.push(`${request.method()} ${path}`)
    await route.fulfill({ status: 501, json: { error: 'Blocked by isolated browser fixture' } })
  })
  await page.goto('/')
  await expect(page.locator('.task-progress')).toBeVisible()
  return {
    async poll() {
      const previous = polls
      await expect.poll(() => polls).toBeGreaterThan(previous)
      // Wait for the browser to consume the intercepted GET, not just the route callback.
      await page.evaluate(() => new Promise<void>(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))))
    },
    verify() { expect(unexpected, 'All API calls must be explicitly mocked GETs').toEqual([]); expect(errors, 'Browser runtime errors').toEqual([]) },
  }
}
async function shot(page: Page, name: string, width: number) {
  await page.screenshot({ path: resolve(screenshots, `ckz15-live-${name}-${width}.png`), fullPage: true })
}

for (const width of [1440, 390]) {
  test(`live snapshots preserve summary, disclosures, scoped nodes and final code at ${width}`, async ({ page }) => {
    test.setTimeout(90_000)
    await page.setViewportSize({ width, height: 1000 })
    const task = fixture()
    progress(task, 'text_delta', 'Inspecting the sample requirements.')
    progress(task, 'tool_use', 'Write safe sample markup', 'Write', 'write-sample')
    const api = await mock(page, task)
    const chat = page.locator('.task-chat'), summary = chat.locator('.task-activity-summary'), group = chat.locator('.process-toggle')
    await expect(summary).toHaveCount(1)
    await expect(summary).toHaveText('Inspecting the sample requirements.')
    await expect(group).toContainText('1 operations')
    await expect(group).toContainText('Elapsed 10s')
    await group.click()
    const operation = chat.locator('.task-operation').first().getByRole('button')
    await operation.click()
    await expect(operation).toHaveAttribute('aria-expanded', 'true')
    await page.getByRole('textbox').fill('Preserved shared draft')

    progress(task, 'tool_result', 'Safe markup saved', 'Write', 'write-sample')
    progress(task, 'text_delta', 'Checking accessibility now.')
    await api.poll()
    await expect(summary).toHaveCount(1)
    await expect(summary).toHaveText('Checking accessibility now.')
    await expect(chat).not.toContainText('Inspecting the sample requirements.')
    await expect(group).toHaveAttribute('aria-expanded', 'true')
    await expect(operation).toHaveAttribute('aria-expanded', 'true')
    await expect(chat.locator('.tool-evidence')).toContainText('Safe markup saved')
    await page.clock.setFixedTime(new Date(start + 15_000))
    await expect(group).toContainText('Elapsed 15s')

    // Every partial delimiter/language/protocol chunk is delivered by a real poll.
    // A MutationObserver also catches a transient rendered protocol flash.
    await page.evaluate(() => {
      const flashes: string[] = []
      ;(window as any).__protocolFlashes = flashes
      new MutationObserver(() => {
        document.querySelectorAll('.task-chat .task-activity-summary').forEach(el => {
          if (/milo_|milestones|continue|`|<thinking/.test(el.textContent || '') || el.querySelector('pre')) flashes.push(el.textContent || '')
        })
      }).observe(document.querySelector('.task-chat')!, { subtree: true, childList: true, characterData: true })
    })
    for (const chunk of ['\n`', '`', '`we', 'flow_', 'progress\n{"milestones":', '[],"continue":true}', '\n```']) {
      progress(task, 'text_delta', chunk)
      await api.poll()
      await expect(summary).toHaveText('Checking accessibility now.')
      await expect(summary.locator('pre')).toHaveCount(0)
      await expect(group).toHaveAttribute('aria-expanded', 'true')
      await expect(operation).toHaveAttribute('aria-expanded', 'true')
    }
    expect(await page.evaluate(() => (window as any).__protocolFlashes)).toEqual([])
    progress(task, 'tool_use', 'Run independent sample checks', 'Bash', 'check-sample', 'verify')
    progress(task, 'tool_result', 'Independent checks passed', 'Bash', 'check-sample', 'verify')
    // 重复的结果事件不能增加唯一操作计数。
    progress(task, 'tool_result', 'Independent checks passed', 'Bash', 'check-sample', 'verify')
    await api.poll()
    await expect(group).toContainText('2 operations')
    await expect(chat.locator('.task-operation')).toHaveCount(2)
    await shot(page, 'running', width)

    await page.locator('[data-node-id="build-step"]').click()
    const detail = page.locator('.task-node-detail')
    await expect(detail.locator('.task-node-requirements')).toHaveCount(0)
    await expect(detail.getByText('Execution steps', { exact: true })).toHaveCount(0)
    await expect(detail.locator('.process-toggle')).toHaveCount(0)
    await expect(detail.locator('strong')).toHaveText('In progress')
    await expect(detail).not.toContainText('Write safe sample markup')
    await expect(chat).toContainText('Write safe sample markup')
    await expect(chat).toContainText('Run independent sample checks')
    await expect(detail).not.toContainText('Run independent sample checks')
    await expect(detail.locator('.task-node-requirements')).toHaveCount(0)

    task.plan[0] = { ...task.plan[0], status: 'reported', artifact_ids: ['sample'] }
    task.artifacts = [{ id: 'sample', name: 'sample.html', sha256: 'safe-mock', size: 42, evidence_id: 'write-sample', created_at: time(20) }]
    task.events.push({ seq: task.events.length + 1, time: time(20), kind: 'proposal', proposal: { text: 'Sample implementation ready.', milestones: [task.plan[0]], continue: true } })
    await api.poll()
    await expect(detail.locator('strong')).toHaveText('Completed')
    await expect(page.locator('[data-node-id="build-step"]')).toHaveClass(/node-succeeded/)
    await expect(page.locator('[data-node-id="build-step"]')).toHaveAttribute('aria-label', 'Build sample, Succeeded')
    await expect(detail).not.toContainText('human acceptance is separate')
    await expect(detail.locator('.process-toggle')).toHaveCount(0)
    await expect(group).toHaveAttribute('aria-expanded', 'true')
    await expect(operation).toHaveAttribute('aria-expanded', 'true')
    await expect(detail.locator('.task-node-requirements')).toHaveCount(0)
    await expect(detail.getByRole('link', { name: 'Download · sample.html' })).toBeVisible()
    await expect(page.locator('.task-global-outputs')).toHaveCount(0)
    await shot(page, 'completed-node', width)

    await page.locator('[data-node-id="verify-step"]').click()
    await expect(detail.locator('.task-node-requirements')).toHaveCount(0)
    await expect(detail).not.toContainText('Pinned accessible sample')
    await expect(detail.getByText('Execution steps', { exact: true })).toHaveCount(0)
    await expect(detail.locator('.process-toggle')).toHaveCount(0)
    await expect(detail.getByRole('heading', { name: 'Verify sample', exact: true })).toBeVisible()
    await expect(detail).not.toContainText('Run independent sample checks')
    await expect(detail).not.toContainText('Write safe sample markup')
    await expect(detail.getByRole('link', { name: 'Download · sample.html' })).toHaveCount(0)
    await expect(chat.getByRole('textbox')).toHaveValue('Preserved shared draft')

    task.status = 'completed'; task.updated_at = time(42)
    task.events.push({ seq: task.events.length + 1, time: time(42), kind: 'completed', text: 'Sample ready.\n\n```ts\nconst accessible = true\n```\n\n```json\n{"continue": false, "milestones": []}\n```' })
    await api.poll()
    await expect(group).toContainText('Duration 42s')
    await expect(chat.locator('.assistant-message pre')).toHaveCount(2)
    await expect(chat.locator('.assistant-message')).toContainText('const accessible = true')
    await expect(chat.locator('.assistant-message')).toContainText('"continue": false')
    await page.clock.setFixedTime(new Date(start + 120_000))
    await api.poll()
    await expect(group).toContainText('Duration 42s')
    await expect(group.locator('.working')).toHaveCount(0)
    await expect(page.getByRole('region', { name: 'Pending decisions', exact: true })).toHaveCount(0)
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await shot(page, 'final-code', width)
    if (width === 390) {
      await page.getByRole('button', { name: 'Hide results', exact: true }).click()
      await chat.locator('.assistant-message pre').last().scrollIntoViewIfNeeded()
      await shot(page, 'final-code-chat', width)
      await page.getByRole('button', { name: 'Show results', exact: true }).click()
    }
    api.verify()
  })

  for (const status of ['paused', 'failed']) test(`${status} terminal snapshot and pending decision layout at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1000 })
    const task = fixture()
    progress(task, 'tool_use', 'Read sample requirements', 'Read', 'write-sample')
    const api = await mock(page, task)
    const group = page.locator('.task-chat .process-toggle')
    await group.click()
    task.status = status; task.updated_at = time(23)
    if (status === 'failed') {
      progress(task, 'tool_result', 'Mock read failed', 'Read', 'write-sample')
      task.events.at(-1)!.progress!.IsError = true
    }
    task.events.push({ seq: task.events.length + 1, time: time(23), kind: status })
    await api.poll()
    await expect(group).toContainText('Duration 23s')
    await expect(group.locator('.working')).toHaveCount(0)
    await expect(page.locator('.task-chat .tool-state')).toHaveText(status === 'failed' ? 'Failed' : 'No result recorded')
    await page.locator('[data-node-id="build-step"]').click()
    await expect(page.locator('.task-node-detail strong')).toHaveText('In progress')
    await expect(page.locator('[data-node-id="build-step"]')).toHaveClass(/node-running/)
    await page.clock.setFixedTime(new Date(start + 100_000))
    await api.poll()
    await expect(group).toContainText('Duration 23s')
    await shot(page, status, width)

    task.status = 'waiting_input'
    task.decisions = [{ id: 'safe-choice', session: task.session, question: { question: 'Which sample color should we use?', reason: 'Only a mock preference; no external action.', type: 'select', options: ['Blue', 'Green'] } }]
    await api.poll()
    await expect(page.locator('.composer-ask')).toBeVisible()
    await expect(page.locator('.task-chat textarea')).toBeHidden()
    await expect(page.locator('.task-chat button[aria-label="Send"]')).toBeHidden()
    await expect(page.locator('.task-chat .composer-ask').getByRole('group', { name: 'Which sample color should we use?', exact: true })).toBeVisible()
    await expect(page.locator('.task-pending-confirmation')).toHaveCount(0)
    await shot(page, `ask-after-${status}`, width)
    task.decisions[0].answer = 'Blue'; task.status = 'paused'
    await api.poll()
    await expect(page.locator('.composer-ask')).toHaveCount(0)
    await expect(page.locator('.task-chat textarea')).toBeVisible()
    await expect(page.locator('.task-pending-confirmation')).toHaveCount(0)
    api.verify()
  })
}
