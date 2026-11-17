import { expect, test } from '@playwright/test'
for (const width of [1440, 390]) test(`chat flow UX ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 900 })
 await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'en') })
 const flows = [{ id: 'review', name: 'Review workspace', revision: 3, description: 'Inspect requirements and validate changes.', nodes: [] }, { id: 'release', name: 'Release checklist', revision: 2, description: 'Verify a release before publishing.', nodes: [] }, { id: 'docs', name: 'Documentation', revision: 1, description: 'Prepare readable documentation.', nodes: [] }]
 let task: any, payload: any
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname, method = route.request().method()
  if (path === '/api/flows') return route.fulfill({ json: { flows } })
  if (path === '/api/skills') return route.fulfill({ json: { skills: [], roots: [] } })
  if (path.startsWith('/api/flows/')) return route.fulfill({ json: { flow: flows.find(f => path.endsWith(f.id)) } })
  if (path === '/api/tasks' && method === 'GET') return route.fulfill({ json: task ? [task] : [] })
  if (path === '/api/tasks' && method === 'POST') {
   payload = route.request().postDataJSON()
   task = { id: 'mock', goal: payload.goal, status: 'running', session: '', created_at: '', updated_at: '', plan: [], flow_reference: { flow_id: payload.flow_id, name: 'Review workspace', version: '3', guidance: 'Pinned sample' }, events: [{ seq: 1, time: '', kind: 'user', text: payload.goal }, { seq: 2, time: '', kind: 'progress', progress: { Kind: 'text_delta', Tool: '', ToolUseID: '', Summary: '', Detail: 'I will inspect the requirements, compare the current interface, then validate the changes. No changes have been completed yet.' } }, { seq: 3, time: '', kind: 'progress', progress: { Kind: 'tool_use', Tool: 'Read', ToolUseID: 'read-1', Summary: 'NOISY_JSON_PAYLOAD', Detail: '{"file":"sample"}' } }] }
   return route.fulfill({ json: { task, active: true } })
  }
  if (path === '/api/tasks/mock') return route.fulfill({ json: { task, active: true } })
  return route.abort()
 })
 await page.goto('/')
 const input = page.getByRole('textbox')
 await input.fill('Inspect the sample workspace\n/')
 await expect(page.getByRole('listbox')).toBeVisible()
 await page.screenshot({ path: info.outputPath(`picker-${width}.png`) })
 await input.fill('Inspect the sample workspace\n/flow review')
 await expect(page.getByRole('listbox').getByRole('option')).toHaveCount(1)
 await input.press('Enter')
 await expect(input).toHaveValue('Inspect the sample workspace\n')
 await expect(page.getByLabel('Selected Flow', { exact: true })).toContainText('Review workspace')
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'Plugins', exact: true }).click(); await page.getByRole('tab', { name: 'Flow', exact: true }).click()
 const cards = page.locator('.flow-library-card'); await expect(cards).toHaveCount(3)
 // 宽屏卡片并排，窄屏上下排列（等入场布局稳定后再量）。
 await expect.poll(async () => { const a = (await cards.nth(0).boundingBox())!, b = (await cards.nth(1).boundingBox())!; return width > 800 ? Math.abs(a.y - b.y) < 1 : b.y > a.y + a.height }).toBe(true)
 await page.screenshot({ path: info.outputPath(`library-${width}.png`) })
 // 打开 Flow 进入编辑页（这些示例 Flow 还没有节点，编辑页显示添加节点的引导）。
 await cards.first().getByRole('button', { name: 'Edit Flow · Review workspace' }).click()
 const editor = page.getByRole('region', { name: 'Edit Flow' }); await expect(editor.getByRole('heading', { name: 'Review workspace', level: 1 })).toBeVisible(); await expect(editor.getByRole('button', { name: 'Add node' })).toBeVisible()
 await expect(page.getByRole('button', { name: 'Use for new task' })).toHaveCount(0)
 await page.getByRole('button', { name: 'Back to Flow library' }).click()
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'New', exact: true }).click()
 await expect(input).toHaveValue('Inspect the sample workspace\n')
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 await expect(page.getByText(/I will inspect the requirements/)).toBeVisible()
 expect(payload).toMatchObject({ goal: 'Inspect the sample workspace', flow_id: 'review' })
 await expect(page.getByText('NOISY_JSON_PAYLOAD', { exact: true })).toBeHidden()
 // 收起任务工作区不丢草稿；收起后标题栏右侧出现「显示任务工作区」，与左侧导航按钮在同一行。
 await page.getByRole('button', { name: 'Collapse task workspace', exact: true }).click()
 await input.fill('Keep my next message')
 const show = page.getByRole('button', { name: 'Show task workspace', exact: true })
 const left = (await page.getByRole('button', { name: 'Toggle navigation' }).boundingBox())!, right = (await show.boundingBox())!
 expect(left.x).toBeLessThan(right.x)
 if (width < 800) expect(left.y + left.height / 2).toBe(right.y + right.height / 2)
 await show.click(); await expect(page.getByRole('complementary', { name: 'Task workspace' })).toBeVisible()
 await page.getByRole('button', { name: 'Collapse task workspace', exact: true }).click(); await expect(input).toHaveValue('Keep my next message')
 await show.click()
 await page.screenshot({ path: info.outputPath(`streaming-${width}.png`), fullPage: true })
 expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
