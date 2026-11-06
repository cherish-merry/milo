import { expect, test } from '@playwright/test'
for (const width of [1440, 390]) test(`create, export, and import Flows at ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 900 })
 await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'en') })
 const starter = { id: 'step-1', title: 'Step 1', description: 'Describe what this step must achieve.', dependencies: [] }
 const flows: any[] = [{ id: 'release-checklist', name: 'Release checklist', revision: 2, description: 'Verify a release.', nodes: [starter], edges: [] }]
 let created: any, imported: string | undefined
 const unexpected: string[] = []
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname, method = route.request().method()
  if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
  if (path === '/api/model-settings') return route.fulfill({ json: { models: [], default_model: '' } })
  if (path === '/api/skills') return route.fulfill({ json: { skills: [], roots: [] } })
  if (path === '/api/tasks') return route.fulfill({ json: [] })
  if (path === '/api/flows' && method === 'GET') return route.fulfill({ json: { flows } })
  if (path === '/api/flows/new' && method === 'POST') {
   created = route.request().postDataJSON()
   const flow = { id: 'onboarding', name: created.name, revision: 1, description: created.description, nodes: [starter], edges: [] }
   flows.push(flow)
   return route.fulfill({ status: 201, json: { flow } })
  }
  if (path === '/api/flows/import' && method === 'POST') {
   imported = route.request().postData() || ''
   const flow = { id: 'portable', name: 'Portable', revision: 1, description: 'Imported copy', nodes: [starter], edges: [] }
   flows.push(flow)
   return route.fulfill({ status: 201, json: { flow } })
  }
  if (path === '/api/flows/release-checklist/export' && method === 'GET') return route.fulfill({ json: { kind: 'milo.flow/v1', exported_at: '2026-10-28T00:00:00Z', flow: { id: 'release-checklist', name: 'Release checklist' } } })
  if (path.startsWith('/api/flows/') && method === 'GET') return route.fulfill({ json: { flow: flows.find(flow => path.endsWith(flow.id)) } })
  unexpected.push(`${method} ${path}`); return route.abort()
 })
 await page.goto('/')
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'Plugins', exact: true }).click(); await page.getByRole('tab', { name: 'Flow', exact: true }).click()
 await page.screenshot({ path: info.outputPath(`flow-library-${width}.png`) })

 // 导出：浏览器真的收到一个可再次导入的文件。
 const download = page.waitForEvent('download')
 await page.getByRole('button', { name: 'Export Flow · Release checklist' }).click()
 expect((await download).suggestedFilename()).toBe('release-checklist-r2.flow.json')
 await expect(page.getByText('Flow file exported.')).toBeVisible()

 // 新建：命名后直接进入编辑器。
 await page.getByRole('button', { name: 'New Flow' }).click()
 await page.getByLabel('Name').fill('Onboarding')
 await page.getByLabel('Description').fill('Bring a new teammate up to speed.')
 await page.getByRole('button', { name: 'Create and edit' }).click()
 await expect(page.locator('.editable-graph')).toBeVisible()
 expect(created).toEqual({ name: 'Onboarding', description: 'Bring a new teammate up to speed.' })
 await page.getByRole('button', { name: 'Flow catalog' }).click()

 // 导入：选中的文件原样交给服务，返回的副本直接打开。
 const document = '{"kind":"milo.flow/v1","flow":{"id":"portable","name":"Portable"}}'
 await page.getByLabel('Import Flow').setInputFiles({ name: 'portable.flow.json', mimeType: 'application/json', buffer: Buffer.from(document) })
 await expect(page.locator('.editable-graph')).toBeVisible()
 expect(imported).toBe(document)
 await page.getByRole('button', { name: 'Flow catalog' }).click()
 await expect(page.getByRole('heading', { name: 'Portable' })).toBeVisible()
 expect(unexpected).toEqual([]); expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
