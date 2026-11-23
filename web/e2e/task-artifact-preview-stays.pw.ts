import { expect, test, type Page } from '@playwright/test'
import type { Task } from '../src/task/model'

// 结果浮层里点开文档预览：在预览里点击、选字、按 Esc，都不能把预览连同浮层一起收掉（用户 11-23：还没复制就退出了）。只用 GET 桩数据。
const task = {
  id: 'preview', name: '三个月工作自评', goal: '写自评', status: 'paused', session: 's', created_at: '2026-11-23T09:00:00Z', updated_at: '2026-11-23T09:00:00Z', decisions: [], plan_state: 'done',
  plan: [{ id: 'a', name: '写出自评', status: 'completed', depends_on: [] }],
  artifacts: [{ id: 'v1', output_id: 'o1', name: 'self-review.md', size: 801, sha256: 'x', evidence_id: 'e', created_at: '2026-11-23T09:00:00Z' }],
  outputs: [{ id: 'o1', title: '三个月工作自评', type: 'file', path: 'self-review.md', node_id: 'a', artifact_id: 'v1', size: 801, versions: [{ artifact_id: 'v1', size: 801, created_at: '2026-11-23T09:00:00Z' }] }],
  events: [{ seq: 1, kind: 'user', text: '写自评', time: '2026-11-23T09:00:00Z' }, { seq: 2, kind: 'completed', time: '2026-11-23T09:00:01Z' }],
} as unknown as Task

async function open(page: Page) {
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'preview') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === '/api/tasks/preview') return route.fulfill({ json: { task, active: false } })
      if (path === '/api/tasks/preview/artifacts/v1') return route.fulfill({ contentType: 'text/plain', body: '# 三个月工作自评\n\n这一段要复制出去。' })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.goto('/')
}

async function check(page: Page) {
  await page.locator('.progress-graph-body .task-output-title').click()
  const dialog = page.getByRole('dialog', { name: /预览 · / })
  const paragraph = dialog.getByText('这一段要复制出去。')
  await expect(paragraph).toBeVisible()
  // 在正文里点一下、拖选一段、再点空白处：预览一直在
  await paragraph.click()
  const box = (await paragraph.boundingBox())!
  await page.mouse.move(box.x + 2, box.y + box.height / 2); await page.mouse.down(); await page.mouse.move(box.x + box.width - 2, box.y + box.height / 2, { steps: 5 }); await page.mouse.up()
  await page.waitForTimeout(500)
  await expect(dialog).toBeVisible()
  expect(await page.evaluate(() => window.getSelection()?.toString())).toContain('复制出去')
  // Esc 只关预览，结果浮层留着
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('.progress-graph-body .is-results')).toBeVisible()
}

test('点「结果」打开的浮层：预览里点击、选字不收起，Esc 只关预览', async ({ page }) => {
  await open(page)
  await page.locator('.progress-graph-results').click()
  await check(page)
})

test('悬停打开的浮层：鼠标移进预览不收起', async ({ page }) => {
  await open(page)
  await page.locator('.progress-graph-results').hover()
  await expect(page.locator('.progress-graph-body .is-results')).toBeVisible()
  await check(page)
})

// 版本：「N 个版本」打开列表，每版可预览；旧版可删，最新版没有删除按钮（用户 11-23：版本要能打开和删除）。
test('交付物版本列表：预览旧版、删除旧版，最新版不能删', async ({ page }, info) => {
  const at = (m: number) => `2026-11-23T0${m}:00:00Z`
  const versions = ['v1', 'v2', 'v3'].map((id, i) => ({ id, output_id: 'o1', name: 'self-review.md', size: 700 + i * 50, sha256: id, evidence_id: 'e', created_at: at(i + 1) }))
  const many = { ...task, artifacts: versions, outputs: [{ ...task.outputs[0], artifact_id: 'v3', size: 800, versions: versions.map(v => ({ artifact_id: v.id, size: v.size, created_at: v.created_at })) }] } as unknown as Task
  let current = many, deleted = ''
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'preview') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [current] })
      if (path === '/api/tasks/preview') return route.fulfill({ json: { task: current, active: false } })
      const version = path.match(/\/artifacts\/(v\d)$/)?.[1]
      if (version) return route.fulfill({ contentType: 'text/plain', body: `# 自评 ${version}\n\n这是${version}的正文。` })
    }
    if (request.method() === 'POST' && path === '/api/tasks/preview/manage') {
      const body = request.postDataJSON(); deleted = body.artifact_id
      const rest = versions.filter(v => v.id !== deleted)
      current = { ...many, artifacts: rest, outputs: [{ ...many.outputs[0], versions: rest.map(v => ({ artifact_id: v.id, size: v.size, created_at: v.created_at })) }] } as unknown as Task
      return route.fulfill({ json: { task: current, active: false } })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.goto('/')
  await page.locator('.progress-graph-results').click()
  await page.getByRole('button', { name: '3 个版本 · 三个月工作自评.md' }).click()
  const dialog = page.getByRole('dialog', { name: '历史版本 · 三个月工作自评.md' })
  const rows = dialog.locator('.task-version')
  await expect(rows).toHaveCount(3)
  await expect(rows.first()).toContainText('第 3 版当前')
  await expect(rows.first().getByRole('button', { name: /删除/ })).toHaveCount(0)
  await page.screenshot({ path: info.outputPath('versions-list.png') })
  // 预览最旧的一版，再回到列表
  await rows.last().locator('.task-version-main').click()
  await expect(page.getByRole('dialog', { name: '预览 · 三个月工作自评.md' }).getByText('这是v1的正文。')).toBeVisible()
  await expect(page.getByText('第 1 版 · 旧版本')).toBeVisible()
  await page.screenshot({ path: info.outputPath('version-preview.png') })
  await page.getByRole('button', { name: '全部版本' }).click()
  // 删除第 1 版：先确认
  await rows.last().getByRole('button', { name: '删除 · 第 1 版' }).click()
  await page.screenshot({ path: info.outputPath('version-confirm.png') })
  await rows.last().getByRole('button', { name: '删除', exact: true }).click()
  await expect(rows).toHaveCount(2)
  expect(deleted).toBe('v1')
  await expect(dialog).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.locator('.progress-graph-body .task-output small')).toContainText('2 个版本')
})
