import { expect, test } from '@playwright/test'

for (const width of [1440, 390]) test(`流式最终输出合并与节点真实产出 ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 1000 })
 await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'feedback') })
 const task = { id: 'feedback', goal: '反馈回归', status: 'paused', events: [
  { seq: 1, kind: 'started', time: '' },
  { seq: 2, kind: 'progress', time: '', progress: { Kind: 'text_delta', Detail: '已核验的最终回复', Summary: '', Tool: '', ToolUseID: '', IsError: false } },
  { seq: 3, kind: 'proposal', time: '', text: '已核验的最终回复', proposal: { text: '已核验的最终回复', continue: false } },
 ], plan: [{ id: 'review', title: '需求评审', status: 'completed', summary: '已核对范围', result: '真实节点产出内容' }] }
 await page.route('**/api/**', route => { expect(route.request().method()).toBe('GET'); return route.fulfill({ json: new URL(route.request().url()).pathname === '/api/tasks' ? [task] : { task, active: false } }) })
 await page.goto('/')
 await expect(page.getByText('已核验的最终回复', { exact: true })).toHaveCount(1)
 await page.locator('[data-node-id="review"]').click()
 await expect(page.locator('.task-node-detail')).toContainText('真实节点产出内容')
 await expect(page.locator('.task-node-detail')).not.toContainText('执行步骤')
 await page.screenshot({ path: info.outputPath(`feedback-${width}.png`), fullPage: true })
})
