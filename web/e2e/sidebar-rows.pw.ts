import { expect, test } from '@playwright/test'

// 侧栏统一（docs/sidebar-unify.md）：目录是和群一样的两行的行，点整行展开收起、收起后刷新仍收起、选中收起目录里的任务时展开一次之后仍能收起；
// 任务行一行：指示点按状态着色，右边是时间，等你 / 停了改写一个词，整句在提示里；没有任务时一句灰字。
test('侧栏：目录行展开收起、任务行的指示点和右格、空状态', async ({ page }) => {
  // 初始化脚本每次导航都会跑，所以这里只写不删：收起状态和选中项要跨 reload 保留。
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.sidebar-open', 'true') })
  const now = new Date().toISOString()
  const workspace = { id: 'ws-milo', name: 'milo', path: '/Users/me/milo' }
  const node = (id: string, status: string) => ({ id, status, summary: '', evidence: [] })
  const tasks = [
    { id: 'a', name: '侧栏样式统一', goal: '侧栏样式统一', status: 'completed', plan_state: 'done', outputs: [{ id: 'o1', type: 'file', status: 'ready' }], session: '', created_at: now, updated_at: now, events: [], plan: [node('n1', 'completed')], workspace },
    { id: 'b', name: '首启引导', goal: '首启引导', status: 'running', session: '', created_at: now, updated_at: now, events: [], plan: [node('n1', 'completed'), node('n2', 'running')], workspace },
    { id: 'd', name: '导出订单', goal: '导出订单', status: 'blocked', pending_permissions: 1, session: '', created_at: now, updated_at: now, events: [], plan: [node('n1', 'running')], workspace },
    { id: 'c', name: '上次周会的记录在哪', goal: '上次周会的记录在哪', mode: 'chat', status: 'completed', session: '', created_at: now, updated_at: now, events: [{ seq: 1, time: now, kind: 'assistant', text: '在 deliverables/周会-11-12.md' }], plan: [] },
  ]
  let list: typeof tasks = tasks
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: list })
    const one = path.match(/^\/api\/tasks\/([^/]+)$/)
    if (one) { const task = list.find(item => item.id === one[1]); return task ? route.fulfill({ json: { task, active: false } }) : route.fulfill({ status: 404, json: { error: 'not found' } }) }
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const nav = page.getByRole('navigation', { name: '任务列表' })
  await expect(nav.getByRole('heading', { name: '任务' })).toBeVisible()

  // 目录行（两行）：名字、首字方块 + 汇总句；没指定目录的用点
  const milo = nav.locator('.task-list-row.is-folder', { hasText: 'milo' })
  await expect(milo.locator('.task-list-mono')).toHaveText('m')
  await expect(milo.locator('.task-list-status-text')).toHaveText('1 件等你 · 1 在做')
  await expect(milo.locator('.task-list-status')).toHaveClass(/is-wait/)
  const loose = nav.locator('.task-list-row.is-folder', { hasText: '未指定目录' })
  await expect(loose.locator('.task-list-status-text')).toHaveText('1 个任务')
  await expect(loose.locator('.task-list-mono')).toHaveText('·')

  // 任务行：指示点按色调着色、整句在提示里；右格是时间，等你的写「等你」
  const done = nav.locator('.task-list-row.is-nested', { hasText: '侧栏样式统一' })
  await expect(done.locator('.task-list-dot')).toHaveClass(/is-done/)
  await expect(done.locator('.task-list-dot')).toHaveAttribute('title', '做好了 · 结果 1')
  await expect(done.locator('.task-list-tail')).toHaveText('刚刚')
  const running = nav.locator('.task-list-row.is-nested', { hasText: '首启引导' })
  await expect(running.locator('.task-list-dot')).toHaveClass(/is-run/)
  await expect(running.locator('.task-list-dot')).toHaveAttribute('title', '在做 · 1/2')
  const waiting = nav.locator('.task-list-row.is-nested', { hasText: '导出订单' })
  await expect(waiting.locator('.task-list-dot')).toHaveClass(/is-wait/)
  await expect(waiting.locator('.task-list-tail')).toHaveText('等你')
  const chat = nav.locator('.task-list-row.is-nested', { hasText: '上次周会的记录在哪' })
  await expect(chat.locator('.task-list-dot')).toHaveAttribute('title', '在 deliverables/周会-11-12.md')
  // 行高一行：任务行不超过 34
  expect(await done.evaluate(el => el.getBoundingClientRect().height)).toBeLessThanOrEqual(34)

  // 点整行收起：任务消失、箭头常驻；刷新后仍收起
  const toggle = milo.locator('.task-folder-toggle')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(done).toHaveCount(0)
  await page.mouse.move(1000, 800)
  await expect(milo.locator('.task-list-caret')).toHaveCSS('opacity', '1')
  await page.reload()
  await expect(nav.locator('.task-list-row.is-folder', { hasText: 'milo' }).locator('.task-folder-toggle')).toHaveAttribute('aria-expanded', 'false')

  // 选中收起目录里的任务：目录展开一次、那一行浮起；之后点目录仍能收起（之前这里会卡住收不起来）
  await page.evaluate(() => localStorage.setItem('milo.task.selected', 'a'))
  await page.reload()
  const miloAgain = nav.locator('.task-list-row.is-folder', { hasText: 'milo' }).locator('.task-folder-toggle')
  await expect(miloAgain).toHaveAttribute('aria-expanded', 'true')
  await expect(nav.locator('.task-list-row.is-nested', { hasText: '侧栏样式统一' })).toHaveClass(/is-selected/)
  await miloAgain.click()
  await expect(miloAgain).toHaveAttribute('aria-expanded', 'false')
  await expect(nav.locator('.task-list-row.is-nested', { hasText: '侧栏样式统一' })).toHaveCount(0)
  await miloAgain.click()
  await expect(miloAgain).toHaveAttribute('aria-expanded', 'true')

  // 空状态
  list = []
  await page.evaluate(() => localStorage.setItem('milo.task.selected', ''))
  await page.reload()
  await expect(nav.locator('.sidebar-empty')).toHaveText('还没有任务。发出的第一条消息就是第一个任务。')
})

// 群行（两行）：不在群里时点整行开群聊、任务仍展开；已在群里时再点收起、再点展开（之前收起只靠悬停才出现的箭头，再点收不起来）；箭头任何时候都只管收起 / 展开。
test('侧栏：群行点整行开群聊，已在群里时再点收起、再点展开', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.sidebar-open', 'true') })
  const now = new Date().toISOString()
  const node = (id: string, status: string) => ({ id, status, summary: '', evidence: [] })
  const role = { id: 'r1', name: '代码助手', enabled: true, avatar: { glyph: '代', color: 'c1' }, job: '写代码', binding: { runtime: 'claude' } }
  const group = { id: 'g1', name: '周会小网页', owner: { runtime: 'claude' }, members: ['r1'], chat_task: 'chat', created_at: now, updated_at: now }
  const tasks = [
    { id: 'chat', name: '周会小网页', goal: '周会小网页', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: now, updated_at: now, events: [], plan: [] },
    { id: 'g-a', name: '会议室预约页', goal: '会议室预约页', group_id: 'g1', status: 'running', session: '', created_at: now, updated_at: now, events: [], plan: [node('n1', 'running')] },
    { id: 'g-b', name: '旧版页面下线', goal: '旧版页面下线', group_id: 'g1', status: 'blocked', pending_permissions: 1, session: '', created_at: now, updated_at: now, events: [], plan: [node('n1', 'running')] },
    // 四个做好了的：群下不再折「做好了 N 个」，而是和目录一样直接列，超过 5 个才折「展开显示」
    ...['三个月工作总结', '前日工作总结', '昨日工作总结', '写一份今天的总结'].map((name, index) => ({ id: `g-done-${index}`, name, goal: name, group_id: 'g1', status: 'completed', plan_state: 'done', outputs: [{ id: `o${index}`, type: 'file', status: 'ready' }], session: '', created_at: now, updated_at: new Date(Date.now() - (index + 1) * 3600_000).toISOString(), events: [], plan: [node('n1', 'completed')] })),
  ]
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: tasks })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles: [role] } })
    const one = path.match(/^\/api\/tasks\/([^/]+)$/)
    if (one) { const task = tasks.find(item => item.id === one[1]); return task ? route.fulfill({ json: { task, active: false } }) : route.fulfill({ status: 404, json: { error: 'not found' } }) }
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  // 群段在「任务列表」那个 nav 外面，所以在整个侧栏里找
  const side = page.locator('aside.task-sidebar')
  const row = side.locator('.task-list-row.is-group', { hasText: '周会小网页' })
  const select = row.locator('.task-list-select'), action = row.locator('.task-list-action')
  const waiting = side.locator('.task-list-row.is-nested', { hasText: '旧版页面下线' })

  // 两行：名字、头像叠（16px）加状态句；群下任务一行，等你的右格写「等你」
  await expect(row.locator('.task-list-status-text')).toHaveText('1 条 @你 · 1 在做')
  await expect(row.locator('.task-list-status')).toHaveClass(/is-wait/)
  await expect(row.locator('.team-avatar').first()).toHaveCSS('width', '16px')
  await expect(waiting.locator('.task-list-tail')).toHaveText('等你')
  expect(await waiting.evaluate(el => el.getBoundingClientRect().height)).toBeLessThanOrEqual(34)

  // 六个任务：等你、在做、三个做好了直接列出来，第六个折在「展开显示」后面；没有「做好了 N 个」那一行
  const nestedRows = side.locator('.task-list-row.is-nested'), fold = side.locator('.sidebar-fold')
  await expect(nestedRows).toHaveCount(5)
  await expect(nestedRows.nth(0)).toContainText('旧版页面下线')
  await expect(nestedRows.nth(1)).toContainText('会议室预约页')
  await expect(nestedRows.nth(2).locator('.task-list-dot')).toHaveClass(/is-done/)
  await expect(fold).toHaveText('展开显示')
  await expect(side.getByText(/做好了 \d+ 个/)).toHaveCount(0)
  await fold.click()
  await expect(nestedRows).toHaveCount(6)
  await expect(fold).toHaveText('收起')
  await fold.click()
  await expect(nestedRows).toHaveCount(5)

  // 选中藏在后面的那个：展开一次、那一行浮起；之后点「收起」仍能收起
  await page.evaluate(() => localStorage.setItem('milo.task.selected', 'g-done-3'))
  await page.reload()
  await expect(side.locator('.task-list-row.is-nested', { hasText: '写一份今天的总结' })).toHaveClass(/is-selected/)
  await expect(fold).toHaveText('收起')
  await fold.click()
  await expect(nestedRows).toHaveCount(5)
  await expect(fold).toHaveText('展开显示')
  await page.evaluate(() => localStorage.setItem('milo.task.selected', ''))
  await page.reload()

  // 还没在群里：点整行开群聊，任务仍展开
  await expect(select).not.toHaveAttribute('aria-current', 'page')
  await select.click()
  await expect(select).toHaveAttribute('aria-current', 'page')
  await expect(action).toHaveAttribute('aria-expanded', 'true')
  await expect(waiting).toBeVisible()

  // 已在群里：再点整行收起，箭头常驻；再点展开
  await select.click()
  await expect(action).toHaveAttribute('aria-expanded', 'false')
  await expect(waiting).toHaveCount(0)
  await page.mouse.move(1000, 800)
  await expect(action).toHaveCSS('opacity', '1')
  await select.click()
  await expect(action).toHaveAttribute('aria-expanded', 'true')
  await expect(waiting).toBeVisible()

  // 箭头本身任何时候都能收起
  await action.click()
  await expect(action).toHaveAttribute('aria-expanded', 'false')
  await expect(select).toHaveAttribute('aria-current', 'page')
})
