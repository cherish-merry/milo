import { expect, test } from '@playwright/test'

// 标签页标题上的数字（用户 12-07：左栏没有未读却显示 2）：每一个都要在左栏看得到；成员的子任务没有自己的行，不算。
const at = new Date(Date.now() - 600_000).toISOString()
const base = { session: '', created_at: at, updated_at: at, plan: [], events: [] }
test('标签页数字和左栏一致，成员的子任务不算', async ({ page }) => {
  const state: Record<string, string> = { plain: 'running', blocked: 'running', chat: 'running', child: 'running', again: 'running', look: 'paused' }
  const tasks = () => [
    { ...base, id: 'look', name: '正在看', goal: 'x' }, { ...base, id: 'plain', name: '普通任务', goal: 'x' }, { ...base, id: 'blocked', name: '要处理', goal: 'x' }, { ...base, id: 'again', name: '又跑起来', goal: 'x' },
    { ...base, id: 'chat', name: '小队', goal: 'x', mode: 'chat', group_id: 'g1' },
    { ...base, id: 'child', name: '成员子任务', goal: 'x', group_id: 'g1', parent: { group_id: 'g1', task_id: 'gone', node_id: 'n', role: 'r' } },
  ].map(task => ({ ...task, status: state[task.id] }))
  // 以前的版本已经把子任务记成未读：打开新版就该清掉。
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'look'); if (!sessionStorage.getItem('once')) { sessionStorage.setItem('once', '1'); localStorage.setItem('milo.task.unread', JSON.stringify({ child: 'finished', deleted: 'finished' })) } })
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: tasks() })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [{ id: 'g1', name: '小队', owner: { runtime: 'claude-code' }, owner_role: 'r', members: [], chat_task: 'chat', created_at: at, updated_at: at }] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles: [{ id: 'r', name: 'G', enabled: true, avatar: { glyph: 'G', color: 'c1' }, job: '', binding: { runtime: 'claude-code' } }] } })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    const one = path.match(/^\/api\/tasks\/([^/]+)$/)
    if (one) return route.fulfill({ json: { task: tasks().find(task => task.id === one[1]), active: false } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const sidebar = page.locator('.task-sidebar'), fresh = sidebar.locator('.task-list-dot.is-new')
  await expect(sidebar.getByText('普通任务')).toBeVisible()
  await expect(page).toHaveTitle('Milo')

  Object.assign(state, { child: 'paused' })
  await page.waitForTimeout(6000)
  await expect(page).toHaveTitle('Milo')

  Object.assign(state, { plain: 'paused', blocked: 'login_required', chat: 'paused', again: 'paused' })
  await expect(page).toHaveTitle('(4) Milo', { timeout: 20_000 })
  await expect(fresh).toHaveCount(4)
  await page.screenshot({ path: '/tmp/milo-repro/tab-count.png', clip: { x: 0, y: 0, width: 420, height: 720 } })

  state.again = 'running'
  await expect(page).toHaveTitle('(3) Milo', { timeout: 20_000 })
  await expect(fresh).toHaveCount(3)
  for (const name of ['普通任务', '要处理']) await sidebar.getByRole('button', { name: new RegExp(name) }).first().click()
  await expect(page).toHaveTitle('(1) Milo')
  await sidebar.locator('.is-group .task-list-select').filter({ hasText: '小队' }).click()
  await expect(page).toHaveTitle('Milo')
  await expect(fresh).toHaveCount(0)
})
