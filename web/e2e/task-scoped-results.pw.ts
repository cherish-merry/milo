import { expect, test } from '@playwright/test'

for (const width of [1440, 390]) test(`中文节点结果隔离与历史协议尾部 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'scope') })
  const plan = [
    { id: 'review', reference_node_id: 'review', status: 'reported', summary: '需求基线已确认：键盘控制与碰撞规则。', evidence: ['write-review'], artifact_ids: ['review'] },
    { id: 'design', reference_node_id: 'design', status: 'in_progress', summary: '技术方案正在设计：逻辑与画布渲染分离。', evidence: [], artifact_ids: ['design'] },
  ]
  const progress = (seq: number, text: string) => ({ seq, time: '2026-10-12T12:00:00Z', kind: 'progress', progress: { Kind: 'text_delta', Summary: text, Detail: '', Tool: '', ToolUseID: '', IsError: false } })
  const task = { id: 'scope', goal: '实现贪吃蛇（模拟数据）', status: 'failed', session: 'same-session', created_at: '', updated_at: '', plan,
    events: [progress(1, '已确认需求。\n```milo_progress\n{"sequence":1,"milestones":['), { seq: 2, time: '', kind: 'milestone_progress', proposal: { text: '', milestones: plan } }, progress(3, ']}\n```'), { seq: 4, time: '', kind: 'proposal', proposal: { text: '全局说明不应复用到任意节点。', milestones: plan } }],
    flow_reference: { flow_id: 'f', name: '研发流程', version: '1', guidance: '', nodes: [{ id: 'review', title: '需求评审', deliverable: '需求评审文档' }, { id: 'design', title: '技术方案设计', deliverable: '技术方案文档', depends_on: ['review'] }] },
    artifacts: ['review', 'design', 'core.js'].map(id => ({ id, name: `deliverables/${id}`, evidence_id: `write-${id}`, sha256: '', size: 1, created_at: '' })) }
  await page.route('**/api/**', route => { expect(route.request().method()).toBe('GET'); const path = new URL(route.request().url()).pathname; return route.fulfill({ json: path === '/api/tasks' ? [task] : path === '/api/runtimes' ? { runtimes: [] } : { task, active: false } }) })
  await page.goto('/')
  const workflow = page.getByRole('tabpanel', { name: '流程', exact: true })
  await expect(workflow.locator('.task-graph-surface')).toBeVisible()
  await expect(workflow.locator('.task-progress > header')).toHaveCount(0)
  await expect(workflow).not.toContainText('执行未完成')
  await expect(workflow).not.toContainText('个步骤已有结果')
  await expect(workflow).not.toContainText('可以先查看已有产物')
  await expect(workflow.getByRole('heading', { name: '可查看的结果' })).toHaveCount(0)
  await page.screenshot({ path: info.outputPath(`workflow-${width}.png`), fullPage: true })
  await page.locator('[data-node-id="review"]').click()
  const detail = page.locator('.task-node-detail')
  await expect(detail).toContainText('需求基线已确认')
  await expect(detail.getByRole('link', { name: '下载 · deliverables/review' })).toBeVisible()
  await expect(detail).not.toContainText('技术方案正在设计')
  await expect(detail).not.toContainText('全局说明')
  await expect(detail.getByText('deliverables/core.js', { exact: true })).toHaveCount(0)
  await expect(workflow.locator('.task-global-outputs')).toHaveCount(0)
  await expect(detail.getByText('deliverables/design', { exact: true })).toHaveCount(0)
  await expect(workflow.locator('.task-global-outputs')).toHaveCount(0)
  await expect(page.locator('.task-activity-summary')).toHaveCount(0)
  // 协议片段仍须从实际对话正文移除，而非只检查已删除的重复摘要。
  const conversation = page.getByRole('region', { name: '任务对话' })
  await expect(conversation).toContainText('全局说明不应复用到任意节点。')
  await expect(conversation).not.toContainText('milo_progress')
  await expect(conversation).not.toContainText(']}')
  await page.screenshot({ path: info.outputPath(`review-${width}.png`), fullPage: true })
  await page.locator('[data-node-id="design"]').click()
  await expect(detail).toContainText('技术方案正在设计')
  await expect(detail.getByRole('link', { name: '下载 · deliverables/design' })).toBeVisible()
  await expect(detail).not.toContainText('需求基线已确认')
  await expect(detail).not.toContainText('全局说明')
  await expect(detail.getByText('deliverables/review', { exact: true })).toHaveCount(0)
  await expect(workflow.locator('.task-global-outputs')).toHaveCount(0)
  await expect(page.getByRole('textbox')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath(`design-${width}.png`), fullPage: true })
  await expect(workflow).toBeVisible()
})
