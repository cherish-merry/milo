import { expect, test } from '@playwright/test'
import type { Task } from '../src/task/model'

// 交付物很多时结果浮层不能长出窗口：限高、框内滚动，最后一项能滚到（用户 11-28：拉太长看不到后面的成果）。只用 GET 桩数据。
const n = 20
const artifacts = Array.from({ length: n }, (_, i) => ({ id: `v${i}`, output_id: `o${i}`, name: `file-${i}.png`, size: 1000 * (i + 1), sha256: `s${i}`, evidence_id: 'e', created_at: '2026-11-28T09:00:00Z' }))
const task = {
  id: 'many', name: '很多交付物', goal: '出图', status: 'paused', session: 's', created_at: '2026-11-28T09:00:00Z', updated_at: '2026-11-28T09:00:00Z', decisions: [], plan_state: 'done',
  plan: [{ id: 'a', name: '出图', status: 'completed', depends_on: [] }],
  artifacts,
  outputs: artifacts.map((a, i) => ({ id: a.output_id, title: `截图 ${i + 1}`, type: 'file', path: a.name, node_id: 'a', artifact_id: a.id, size: a.size, versions: [{ artifact_id: a.id, size: a.size, created_at: a.created_at }] })),
  events: [{ seq: 1, kind: 'user', text: '出图', time: '2026-11-28T09:00:00Z' }, { seq: 2, kind: 'completed', time: '2026-11-28T09:00:01Z' }],
} as unknown as Task

test('交付物很多：结果浮层不超出窗口，能滚到最后一项', async ({ page }, info) => {
  await page.setViewportSize({ width: 1280, height: 720 })
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'many') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === '/api/tasks/many') return route.fulfill({ json: { task, active: false } })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.goto('/')
  await page.locator('.progress-graph-results').click()
  const panel = page.locator('.progress-graph-body .is-results')
  await expect(panel).toBeVisible()
  const box = (await panel.boundingBox())!
  expect(box.y + box.height).toBeLessThanOrEqual(720)
  await page.screenshot({ path: info.outputPath('results-top.png') })
  const last = panel.getByRole('button', { name: '截图 20.png', exact: true })
  await expect(last).not.toBeInViewport()
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  await page.mouse.wheel(0, 2000)
  await expect(last).toBeInViewport()
  await page.screenshot({ path: info.outputPath('results-bottom.png') })
})
