import { expect, test } from '@playwright/test'
import { ambientRead } from './ambient'
for (const width of [1440, 390]) test(`main workspace full editable flow canvas at ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 960 })
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'en'))
  let flow = { id: 'release', name: 'Product release · Review, build and deliver', revision: 4, description: 'A reusable branching release process. Review independently, then deliver together.', nodes: [
    { id: 'brief', title: 'Clarify the brief', description: 'Understand the goal and constraints.', dependencies: [] },
    { id: 'design', title: 'Design the complete responsive experience with accessible interactions', description: 'Prepare a complete, accessible design.', dependencies: ['brief'] },
    { id: 'build', title: 'Build and test', description: 'Implement and validate the deliverables.', dependencies: ['brief'] },
    { id: 'ship', title: 'Review & deliver', description: 'Review both workstreams before delivery.', dependencies: ['design', 'build'] },
  ], transitions: [{ id: 'rework', from: 'ship', to: 'build', on: 'failure', max_fires: 2 }] }
  const unexpected: string[] = []; const saves: any[] = []
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname, method = route.request().method()
  if (path === '/api/runtimes' && method === 'GET') return route.fulfill({ json: { runtimes: [] } })
    if (path === '/api/tasks' && method === 'GET') return route.fulfill({ json: [] })
    if (path === '/api/flows' && method === 'GET') return route.fulfill({ json: { flows: [flow] } })
    if (path === '/api/skills' && method === 'GET') return route.fulfill({ json: { skills: [], roots: [] } })
    if (path === '/api/flows/release' && method === 'GET') return route.fulfill({ json: { flow } })
    if (path === '/api/flows/release' && method === 'PATCH') {
      const body = route.request().postDataJSON(); saves.push(body)
      flow = { ...flow, ...body, revision: flow.revision + 1, nodes: body.nodes.map((n: any) => ({ ...n, description: n.objective })) } as typeof flow
      return route.fulfill({ json: { flow } })
    }
    if (!ambientRead(method, path)) unexpected.push(`${method} ${path}`)
    return route.abort()
  })
  await page.goto('/'); await page.getByRole('textbox').fill('Retain this conversation draft while I design')
  if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
  await page.getByRole('button', { name: 'Plugins', exact: true }).click(); await page.getByRole('tab', { name: 'Flow', exact: true }).click()
  await page.getByRole('button', { name: /^Edit Flow ·/ }).click()
  const editor = page.getByRole('region', { name: 'Edit Flow' })
  await expect(editor.locator('.editable-graph')).toBeVisible()
  await expect(editor.locator('[data-node-id]')).toHaveCount(4)
  // 编辑页画出依赖连线（四条主流程连线）；返工回路不在模板编辑页里编辑。
  await expect(editor.getByRole('button', { name: /· Main flow$/ })).toHaveCount(4)
  await expect(page.getByRole('button', { name: 'Create run', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Fit canvas', exact: true }).click()
  await page.screenshot({ path: info.outputPath('flow-canvas.png') })
  const zoom = editor.getByRole('group', { name: 'Canvas zoom' }).getByRole('status'); const before = await zoom.textContent()
  await page.getByRole('button', { name: 'Zoom in', exact: true }).click(); await expect(zoom).not.toHaveText(before!)
  await page.getByRole('button', { name: 'Fit canvas', exact: true }).click()
  // 在非整数缩放下拖动：世界坐标必须保留小数。
  await page.getByRole('button', { name: 'Zoom in', exact: true }).click()
  const nodeBox = (await page.locator('[data-node-id="brief"]').boundingBox())!
  await page.mouse.move(nodeBox.x + nodeBox.width / 2, nodeBox.y + nodeBox.height / 2)
  await page.mouse.down(); await page.mouse.move(nodeBox.x + nodeBox.width / 2 + 37, nodeBox.y + nodeBox.height / 2 + 23, { steps: 6 }); await page.mouse.up()
  // 键盘选中节点后在侧栏编辑它的名称。
  await page.locator('[data-node-id="brief"]').focus(); await page.keyboard.press('Enter')
  const inspector = editor.getByRole('complementary', { name: 'Node' })
  await expect(inspector).toBeVisible()
  await inspector.getByLabel('Node name', { exact: true }).fill('Clarify the customer outcome')
  await expect(editor).toContainText('Unsaved changes')
  // 有未保存的修改时返回列表要先确认；取消后修改仍在。
  await page.getByRole('button', { name: 'Back to Flow library', exact: true }).click()
  await expect(page.getByText('Discard unsaved changes?')).toBeVisible()
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel', exact: true }).click()
  await expect(inspector.getByLabel('Node name', { exact: true })).toHaveValue('Clarify the customer outcome')
  await page.screenshot({ path: info.outputPath('flow-node-editor.png') })
  await editor.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(editor.getByText('Saved.', { exact: true })).toBeVisible()
  expect(saves).toHaveLength(1); expect(saves[0].base_revision).toBe(4)
  expect(Object.values(saves[0].presentation.node_positions).some((p: any) => !Number.isInteger(p.x) || !Number.isInteger(p.y))).toBe(true)
  expect(saves[0].nodes[0].title).toBe('Clarify the customer outcome')
  expect(saves[0].nodes[3].dependencies).toEqual(['design', 'build'])
  await expect(page.getByRole('button', { name: 'Use for new task', exact: true })).toHaveCount(0)
  // 保存后返回列表不再询问；重新打开时节点停在保存的位置。
  await page.getByRole('button', { name: 'Back to Flow library', exact: true }).click()
  await expect(page.getByText('Discard unsaved changes?')).toHaveCount(0)
  await page.getByRole('button', { name: /^Edit Flow ·/ }).click()
  const reloadedNode = page.locator('[data-node-id="brief"]').locator('xpath=../..')
  await expect(reloadedNode).toHaveAttribute('x', String(saves[0].presentation.node_positions.brief.x))
  await expect(reloadedNode).toHaveAttribute('y', String(saves[0].presentation.node_positions.brief.y))
  expect(unexpected).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
