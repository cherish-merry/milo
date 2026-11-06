import { expect, test } from '@playwright/test'
import type { Task } from '../src/task/model'
for (const width of [1440, 390]) test(`reusable Flow reference and safe task artifact at ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 900 }); await page.addInitScript(() => localStorage.setItem('milo.locale', 'en'))
 const flows = [{ id: 'saved-flow', name: 'Release checklist', revision: 4, description: 'Review before release', nodes: [] }]
 let task: Task | undefined, created: any, previews = 0
 const unexpected: string[] = []
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname, method = route.request().method()
  if (path === '/api/runtimes' && method === 'GET') return route.fulfill({ json: { runtimes: [] } })
  if (path === '/api/flows' && method === 'GET') return route.fulfill({ json: { flows } })
  if (path === '/api/skills' && method === 'GET') return route.fulfill({ json: { skills: [], roots: [] } })
  if (path === '/api/flows/saved-flow' && method === 'GET') return route.fulfill({ json: { flow: flows[0] } })
  if (path === '/api/tasks' && method === 'GET') return route.fulfill({ json: task ? [task] : [] })
  if (path === '/api/tasks' && method === 'POST') {
   created = route.request().postDataJSON(); task = { id: 'task-1', goal: created.goal, status: 'completed', session: '', created_at: '', updated_at: '', events: [], plan: [{ id: 'result', summary: '生成示例结果', status: 'reported', evidence: ['tool-1'], artifact_ids: ['artifact-1'] }], flow_reference: { flow_id: created.flow_id, name: 'Release checklist', version: '4', guidance: 'Pinned original guidance' }, artifacts: [{ id: 'artifact-1', name: 'result.html', sha256: 'abc123', size: 31, evidence_id: 'tool-1', created_at: '2026-10-10' }] }
   return route.fulfill({ json: { task, active: false } })
  }
  if (path === '/api/tasks/task-1' && method === 'GET') return route.fulfill({ json: { task, active: false } })
  if (path === '/api/tasks/task-1/artifacts/artifact-1' && method === 'GET') { previews++; return route.fulfill({ contentType: 'text/plain', body: '<script>window.artifactExecuted=true</script>' }) }
  unexpected.push(`${method} ${path}`); return route.abort()
 })
 await page.goto('/'); await page.getByRole('textbox').fill('Keep this task draft')
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'Plugins', exact: true }).click(); await page.getByRole('tab', { name: 'Flow', exact: true }).click()
 await page.getByRole('button', { name: 'Open canvas · Release checklist' }).click(); await expect(page.locator('.editable-graph')).toBeVisible()
 await expect(page.getByRole('button', { name: 'Use for new task' })).toHaveCount(0)
 await page.getByRole('button', { name: 'Flow catalog' }).click()
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'New', exact: true }).click(); await expect(page.getByRole('textbox')).toHaveValue('Keep this task draft')
 await page.getByRole('textbox').fill('Keep this task draft\n/flow release'); await page.getByRole('option', { name: /Release checklist/ }).click()
 await page.getByRole('button', { name: 'Send', exact: true }).click(); await expect(page.getByRole('complementary',{name:'Task workspace'})).toBeVisible(); await expect(page.locator('.task-global-outputs')).toHaveCount(0); await page.locator('[data-node-id="result"]').click(); await expect(page.locator('.task-node-detail').getByRole('heading', { name: 'Available results' })).toBeVisible(); expect(created.flow_id).toBe('saved-flow'); expect(previews).toBe(0)
 await expect(page.getByText('Source & diagnostics',{exact:true})).toHaveCount(0); await expect(page.getByText('Pinned original guidance')).toHaveCount(0)
 await page.getByRole('button', { name: 'Preview · result.html' }).click(); await expect(page.getByText(/Preview unavailable for this format/)).toBeVisible()
 expect(await page.evaluate(() => (window as any).artifactExecuted)).toBeUndefined(); await expect(page.getByRole('link', { name: 'Download · result.html' })).toBeVisible(); expect(previews).toBe(0)
 await page.screenshot({ path: info.outputPath('task-artifact-preview.png') })
 await page.reload(); await expect(page.getByRole('complementary',{name:'Task workspace'})).toBeVisible(); await expect(page.getByText('Reference · Release checklist · v4')).toHaveCount(0)
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'Plugins', exact: true }).click(); await page.getByRole('tab', { name: 'Flow', exact: true }).click(); await expect(page.getByRole('heading', { name: 'Release checklist' })).toBeVisible(); await expect(page.getByRole('button', { name: 'Back to conversation' })).toHaveCount(0)
 expect(unexpected).toEqual([]); expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
