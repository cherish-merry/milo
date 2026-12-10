import { expect, test, type Page } from '@playwright/test'

// Markdown 预览（用户 12-10：没有目录、内容挤在一起）：标题 3 个以上时左边有目录，点了跳过去、读到哪节亮哪节；
// 窄屏目录收进正文顶上；表格放不下整张横向滑动，不把每格挤成一字一行。
const at = '2026-12-10T09:00:00Z'
const section = (n: number) => `## 第 ${n} 节\n\n${'这一节的正文，写得长一点好让页面能滚动。'.repeat(12)}\n\n| 时间 | 谁 | 做什么 | 用时 |\n|---|---|---|---|\n| 12:09:30 | 统筹（Opus） | 自己先翻两个仓库，再把摸底派给把关 | 1 分 40 秒 |\n`
const doc = `# 分析报告\n\n开头一段。\n\n${[1, 2, 3, 4, 5].map(section).join('\n')}`

async function open(page: Page, width: number, text = doc) {
  await page.setViewportSize({ width, height: 860 })
  const task = { id: 'md', name: '分析', goal: '分析', status: 'paused', session: 's', created_at: at, updated_at: at, plan: [{ id: 'a', name: '分析', status: 'completed', depends_on: [] }],
    artifacts: [{ id: 'a0', output_id: 'o0', name: '报告.md', size: text.length, sha256: 's', evidence_id: 'e', created_at: at }],
    outputs: [{ id: 'o0', title: '报告', type: 'file', path: '/w/报告.md', node_id: 'a', artifact_id: 'a0', size: text.length, versions: [{ artifact_id: 'a0', size: text.length, created_at: at }] }],
    events: [{ seq: 1, kind: 'user', text: '分析', time: at }, { seq: 2, kind: 'completed', time: at }] }
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'md') })
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: [task] })
    if (path === '/api/tasks/md') return route.fulfill({ json: { task, active: false } })
    if (path.endsWith('/artifacts/a0')) return route.fulfill({ contentType: 'text/plain; charset=utf-8', body: text })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  await page.locator('.progress-graph-results').click()
  await page.locator('.progress-graph-body .task-output-title').first().click()
}

test('电脑宽度：左边目录，点了跳过去、跟着阅读位置高亮；表格不挤', async ({ page }) => {
  await open(page, 1512)
  const toc = page.getByRole('navigation', { name: '目录' })
  // 唯一的一级标题是文档名，不进目录。
  await expect(toc.getByRole('link')).toHaveText(['第 1 节', '第 2 节', '第 3 节', '第 4 节', '第 5 节'])
  await expect(toc.getByRole('link', { name: '第 1 节' })).toHaveAttribute('aria-current', 'location')
  await toc.getByRole('link', { name: '第 4 节' }).click()
  await expect(page.getByRole('heading', { name: '第 4 节' })).toBeInViewport()
  await expect(toc.getByRole('link', { name: '第 4 节' })).toHaveAttribute('aria-current', 'location')
  await expect(toc).toBeInViewport()
  // 「12:09:30」这种短内容一行放下。
  const cell = page.locator('.fp-markdown td').first()
  expect((await cell.boundingBox())!.height).toBeLessThan(48)
})

test('手机宽度：目录收进正文顶上，表格整张横向滑动', async ({ page }) => {
  await open(page, 390)
  await expect(page.getByRole('navigation', { name: '目录' })).toBeHidden()
  const inline = page.locator('.fp-toc-inline')
  await inline.locator('summary').click()
  await inline.getByRole('link', { name: '第 3 节' }).click()
  await expect(page.getByRole('heading', { name: '第 3 节' })).toBeInViewport()
  const table = page.locator('.fp-markdown table').first()
  expect(await table.evaluate(element => element.scrollWidth > element.clientWidth)).toBe(true)
  expect((await page.locator('.fp-markdown td').nth(2).boundingBox())!.width).toBeGreaterThanOrEqual(120)
})

test('标题少的短文档不放目录', async ({ page }) => {
  await open(page, 1512, '# 说明\n\n## 一\n\n正文。\n\n## 二\n\n正文。')
  await expect(page.locator('.fp-markdown h2').first()).toBeVisible()
  await expect(page.getByRole('navigation', { name: '目录' })).toHaveCount(0)
  await expect(page.locator('.fp-toc-inline')).toHaveCount(0)
})
