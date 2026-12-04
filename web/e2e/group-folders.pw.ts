import { test, expect } from '@playwright/test'

// 群不绑定工作目录（用户 12-03）：拉群时不选目录；群聊页头「目录」药丸里添加、移除多个目录。
for (const width of [1440, 390]) test(`群里添加和移除多个目录 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'chat') })
  const now = new Date().toISOString()
  const roles = [{ id: 'g', name: 'G', enabled: true, avatar: { glyph: 'G', color: 'c1' }, job: '群主', binding: { runtime: 'claude-code' } }]
  const directories = [
    { id: 'w1', name: 'milo-website', path: '/Users/me/code/milo-website', updated_at: now },
    { id: 'w2', name: 'milo-docs', path: '/Users/me/code/milo-docs', updated_at: now },
  ]
  const group: Record<string, unknown> = { id: 'g1', name: '官网改版', owner: { runtime: 'claude-code' }, owner_role: 'g', members: [], chat_task: 'chat', folders: [], created_at: now, updated_at: now }
  const chat = { id: 'chat', name: '官网改版', goal: '官网改版', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: now, updated_at: now, plan: [], events: [] }
  const patches: { body: { folders?: string[] }; header: string | null }[] = []
  await page.route('**/api/**', route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (path === '/api/groups/g1' && request.method() === 'PATCH') {
      const body = request.postDataJSON()
      patches.push({ body, header: request.headers()['x-milo-workspace'] ?? null })
      group.folders = (body.folders as string[]).map(id => directories.find(item => item.id === id))
      return route.fulfill({ json: { group } })
    }
    if (path === '/api/workspaces') return route.fulfill({ json: { workspaces: directories, native_picker: false } })
    if (path === '/api/tasks') return route.fulfill({ json: [chat] })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/chat') return route.fulfill({ json: { task: chat, active: false, inbox: [], topics: {} } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')

  // 页头第二行不再写「默认工作空间」；目录药丸一开始写「目录」。
  await expect(page.locator('.team-header-title p')).not.toContainText('默认工作空间')
  const pill = page.getByRole('button', { name: '目录 0 个' })
  await pill.click()
  const menu = page.getByRole('dialog', { name: '目录' })
  await expect(menu).toContainText('还没有添加目录')

  for (const name of ['milo-website', 'milo-docs']) {
    await menu.getByRole('button', { name: '添加目录' }).click()
    await page.locator('.workspace-popover').getByRole('button', { name: new RegExp(name) }).click()
    await expect(menu.getByText(name, { exact: true })).toBeVisible()
  }
  expect(patches.map(item => item.body.folders)).toEqual([['w1'], ['w1', 'w2']])
  expect(patches.every(item => item.header === '1')).toBe(true)
  await expect(page.getByRole('button', { name: '目录 2 个' })).toBeVisible()
  // 弹层完整留在窗口里。
  const box = await menu.boundingBox()
  expect(box!.x).toBeGreaterThanOrEqual(0)
  expect(box!.x + box!.width).toBeLessThanOrEqual(width)
  await page.screenshot({ path: info.outputPath(`group-folders-${width}.png`) })

  await menu.locator('.team-members-item', { hasText: 'milo-website' }).hover()
  await menu.getByRole('button', { name: '移除目录 milo-website' }).click()
  await expect.poll(() => patches.at(-1)?.body.folders).toEqual(['w2'])
  await expect(menu.getByText('milo-website', { exact: true })).toHaveCount(0)
})

test('拉群时不选工作目录', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  const roles = [{ id: 'g', name: 'G', enabled: true, avatar: { glyph: 'G', color: 'c1' }, job: '群主', binding: { runtime: 'claude-code' } }]
  let created: unknown
  await page.route('**/api/**', route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (path === '/api/groups' && request.method() === 'POST') { created = request.postDataJSON(); return route.fulfill({ status: 201, json: { group: { id: 'g1', name: '新群', owner: { runtime: 'claude-code' }, members: [], chat_task: 'c', created_at: '', updated_at: '' } } }) }
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [] } })
    if (path === '/api/tasks') return route.fulfill({ json: [] })
    if (path === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T08:12:00Z', runtime: 'claude-code' } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  await page.getByRole('button', { name: '拉一个群' }).first().click()
  const dialog = page.getByRole('dialog', { name: '拉一个群' })
  await expect(dialog.getByText('工作目录')).toHaveCount(0)
  await expect(dialog.locator('.workspace-trigger')).toHaveCount(0)
  await dialog.getByRole('textbox').first().fill('新群')
  await dialog.getByRole('button', { name: /拉群|创建|确定/ }).last().click()
  await expect.poll(() => created).toMatchObject({ name: '新群', owner_role: 'g' })
  expect(created).not.toHaveProperty('workspace_id')
})
