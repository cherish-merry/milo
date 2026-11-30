import { test, expect } from '@playwright/test'

// 群聊里的提问（用户 11-30）：成员的问题由群主 @你 转问，直接在群聊里用下面的输入框回答；没有「其他」选项；
// 群主停在要你定的一项时也在群聊回复，不跳任务页；答过的记录按「问题：… / 你的回答：…」两行显示。
for (const width of [1440, 390]) test(`群聊里直接回答群主 @你 的提问 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'chat') })
  const now = new Date().toISOString(), earlier = new Date(Date.now() - 600_000).toISOString()
  const roles = [
    { id: 'claude', name: 'claude', enabled: true, avatar: { glyph: '主', color: 'c1' }, job: '群主', binding: { runtime: 'claude' } },
    { id: 'gpt', name: 'gpt', enabled: true, avatar: { glyph: 'g', color: 'c3' }, job: '查日志', binding: { runtime: 'codex' } },
  ]
  const group = { id: 'g1', name: '日常干活', owner: { runtime: 'claude' }, owner_role: 'claude', members: ['gpt'], chat_task: 'chat', created_at: now, updated_at: now }
  const node = (id: string, status: string) => ({ id, status, summary: '', evidence: [] })
  const chat = { id: 'chat', name: '日常干活', goal: '日常干活', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: earlier, updated_at: now, plan: [], events: [
    { seq: 1, kind: 'user', time: earlier, text: '查一下华语服游戏圈日志' },
    { seq: 2, kind: 'group_task', time: earlier, origin: { kind: 'task', id: 'logs', title: '华语服游戏圈日志' } },
    { seq: 3, kind: 'group_task', time: earlier, origin: { kind: 'task', id: 'gate', title: '菲律宾服日志' } },
    { seq: 4, kind: 'relay', time: earlier, text: '「现有目录没有游戏圈服务端日志，你手头有只读日志查询链接吗？」跳过了这个问题', origin: { kind: 'member', id: 'gpt', title: 'gpt', topic: 'logs' } },
    { seq: 5, kind: 'relay', time: earlier, text: '问题：日志查多长时间？\n你的回答：最近 1 小时', origin: { kind: 'member', id: 'gpt', title: 'gpt', topic: 'logs' } },
  ] }
  const tasks = [
    chat,
    { id: 'logs', name: '华语服游戏圈日志', goal: '华语服游戏圈日志', group_id: 'g1', status: 'running', waiting_members: ['gpt'], session: '', created_at: earlier, updated_at: now, events: [], plan: [node('n1', 'in_progress')] },
    { id: 'gate', name: '菲律宾服日志', goal: '菲律宾服日志', group_id: 'g1', status: 'completed', plan_state: 'blocked', session: '', created_at: earlier, updated_at: now, events: [], plan: [node('n1', 'blocked')] },
  ]
  const inbox = [
    { kind: 'question', role: 'gpt', name: 'gpt', glyph: 'g', color: 'c3', task_id: 'child', parent_id: 'logs', parent_name: '华语服游戏圈日志', node: '查报错', since: now,
      question: { id: 'q1', created_at: now, questions: [{ id: 'k', question: '用哪个只读密钥查日志？', allow_other: true, options: [{ label: '桌面上的密钥文件' }, { label: '先不查' }] }] } },
    { kind: 'stopped', role: 'claude', name: 'claude', glyph: '主', color: 'c1', task_id: 'gate', parent_id: 'gate', parent_name: '菲律宾服日志', node: '确认服务是否部署', reason: '菲律宾服近三天一条日志都没有，要先确认服务部署了没有', since: now },
  ]
  const posts: { path: string; body: unknown }[] = []
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (route.request().method() === 'POST') { posts.push({ path, body: route.request().postDataJSON() }); return route.fulfill({ json: { accepted: true, delivered: true } }) }
    if (path === '/api/tasks') return route.fulfill({ json: tasks })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/chat') return route.fulfill({ json: { task: chat, active: false, inbox, topics: {} } })
    const one = path.match(/^\/api\/tasks\/([^/]+)$/)
    if (one) { const task = tasks.find(item => item.id === one[1]); return task ? route.fulfill({ json: { task, active: false } }) : route.fulfill({ status: 404, json: { error: 'not found' } }) }
    return route.fulfill({ json: {} })
  })
  await page.goto('/')

  // 成员的提问：说话的是群主，@你，写明替谁问；没有「其他」，也没有卡片里的文本框。
  const ask = page.locator('.team-reply.is-ask')
  await expect(ask.locator('.team-reply-who')).toHaveText('claude')
  await expect(ask).toContainText('@你')
  await expect(ask).toContainText('gpt 问：')
  await expect(ask.getByRole('radio', { name: /其他/ })).toHaveCount(0)
  await expect(ask.getByRole('textbox')).toHaveCount(0)

  // 答过的记录：旧格式也拆成两行。
  const records = page.locator('.team-reply.is-you .team-reply-text')
  await page.locator('[data-topic="logs"] .team-thread-open').click()
  await expect(records.first()).toHaveText('问题：现有目录没有游戏圈服务端日志，你手头有只读日志查询链接吗？\n你的回答：已跳过')
  await expect(records.nth(1)).toHaveText('问题：日志查多长时间？\n你的回答：最近 1 小时')

  // 群主停在要你定的一项：不再有「去任务回答」，在群聊里直接回复。
  const gate = page.locator('.team-reply.is-stopped')
  await expect(gate).toContainText('直接在下面的输入框回复')
  await expect(page.getByRole('button', { name: '去任务回答' })).toHaveCount(0)

  // 输入框默认回答最早的那个提问。
  const composer = page.locator('.composer textarea')
  await expect(page.locator('.composer-flow-chip.is-target')).toContainText('回答「用哪个只读密钥查日志？」')
  await expect(composer).toHaveAttribute('placeholder', '写你的回答，发送即提交…')
  await page.screenshot({ path: info.outputPath(`group-ask-${width}.png`) })
  await composer.fill('用桌面 sls-query-secret.txt 里的只读密钥')
  await composer.press('Enter')
  await expect.poll(() => posts[0]).toEqual({ path: '/api/tasks/child/questions/q1/answer', body: { answers: { k: ['用桌面 sls-query-secret.txt 里的只读密钥'] }, skipped: false } })

  // 点一下停下的那一条，输入框就转去回复它：话送进那个任务。
  await gate.click()
  await expect(page.locator('.composer-flow-chip.is-target')).toContainText('回答「菲律宾服近三天')
  await composer.fill('服务已经部署，再查一次')
  await composer.press('Enter')
  await expect.poll(() => posts.at(-1)).toEqual({ path: '/api/tasks/chat/relay', body: { target: 'gate', message: '服务已经部署，再查一次' } })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
})

// 群里新说的话被群主转进了已有话题：主干里留一行入口；结果回到话题后，那一行直接露出结论，点了跳到话题（用户 11-30）。
test('转进旧话题的请求在主干里有入口和结果', async ({ page }, info) => {
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'chat') })
  const t = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()
  const roles = [{ id: 'claude', name: 'claude', enabled: true, avatar: { glyph: '主', color: 'c1' }, job: '群主', binding: { runtime: 'claude' } }, { id: 'gpt', name: 'gpt', enabled: true, avatar: { glyph: 'g', color: 'c3' }, job: '查日志', binding: { runtime: 'codex' } }]
  const group = { id: 'g1', name: '日常干活', owner: { runtime: 'claude' }, owner_role: 'claude', members: ['gpt'], chat_task: 'chat', created_at: t(60), updated_at: t(0) }
  const chat = { id: 'chat', name: '日常干活', goal: '日常干活', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: t(60), updated_at: t(0), plan: [], events: [
    { seq: 1, kind: 'user', time: t(60), text: '查华语服对戒报错' },
    { seq: 2, kind: 'group_task', time: t(60), origin: { kind: 'task', id: 'ring', title: '华语服对戒报错排查' } },
    { seq: 3, kind: 'user', time: t(20), text: '查一下线上华语服对戒近一周的报错情况。' },
    { seq: 4, kind: 'proposal', time: t(19), text: '已经让 gpt 去查华语服线上最近 7 天对戒相关的报错。' },
    { seq: 5, kind: 'owner_relay', time: t(19), text: '用户追加：把时间范围扩大到最近7天', origin: { kind: 'member', id: 'gpt', title: 'gpt', topic: 'ring' } },
  ] }
  const tasks = [chat, { id: 'ring', name: '华语服对戒报错排查', goal: '华语服对戒报错排查', group_id: 'g1', status: 'completed', plan_state: 'done', session: '', created_at: t(60), updated_at: t(1), events: [], plan: [{ id: 'n1', status: 'completed', summary: '', evidence: [] }] }]
  const topics = { ring: [
    { key: 'm1', at: t(50), who: 'owner', task_id: 'ring', text: '华语正式服过去 24 小时里有 10 条报错。' },
    { key: 'm2', at: t(1), who: 'owner', task_id: 'ring', text: '华语正式服近 7 天和对戒有关的 16 条报错都只是加密豁免日志，不影响功能。' },
  ] }
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: tasks })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/chat') return route.fulfill({ json: { task: chat, active: false, inbox: [], topics } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const row = page.locator('.team-forward')
  await expect(row).toHaveClass(/has-news/)
  await expect(row).toContainText('话题「华语服对戒报错排查」有新回复')
  await expect(row).toContainText('近 7 天和对戒有关的 16 条报错')
  await expect(row).not.toContainText('过去 24 小时')
  await page.screenshot({ path: info.outputPath('forward-row.png') })
  await row.locator('.team-forward-news').click()
  await expect(page.locator('[data-topic="ring"]')).toHaveClass(/is-open/)
})

// 这一轮新开的任务：群主派给成员的那句不是“转进旧话题”，不出入口行（用户 11-30：消息不该出现在这）。
test('新开任务时不出现转进旧话题的入口', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'chat') })
  const t = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()
  const roles = [{ id: 'claude', name: 'claude', enabled: true, avatar: { glyph: '主', color: 'c1' }, job: '群主', binding: { runtime: 'claude' } }, { id: 'gpt', name: 'gpt', enabled: true, avatar: { glyph: 'g', color: 'c3' }, job: '查日志', binding: { runtime: 'codex' } }]
  const group = { id: 'g1', name: '日常干活', owner: { runtime: 'claude' }, owner_role: 'claude', members: ['gpt'], chat_task: 'chat', created_at: t(60), updated_at: t(0) }
  const chat = { id: 'chat', name: '日常干活', goal: '日常干活', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: t(60), updated_at: t(0), plan: [], events: [
    { seq: 1, kind: 'user', time: t(20), text: '查一下线上华语服对戒近一周的报错情况。' },
    { seq: 2, kind: 'proposal', time: t(19), text: '开了「华语服对戒周报错」任务，交给 gpt。' },
    { seq: 3, kind: 'group_task', time: t(19), origin: { kind: 'task', id: 'week', title: '华语服对戒周报错' } },
    { seq: 4, kind: 'owner_relay', time: t(18), text: '派活', origin: { kind: 'member', id: 'gpt', title: 'gpt', topic: 'week' } },
  ] }
  const tasks = [chat, { id: 'week', name: '华语服对戒周报错', goal: '华语服对戒周报错', group_id: 'g1', status: 'completed', plan_state: 'done', session: '', created_at: t(19), updated_at: t(1), events: [], plan: [{ id: 'n1', status: 'completed', summary: '', evidence: [] }] }]
  const topics = { week: [{ key: 'm1', at: t(1), who: 'owner', task_id: 'week', text: '近 7 天 16 条报错都只是加密豁免日志。' }] }
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: tasks })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/chat') return route.fulfill({ json: { task: chat, active: false, inbox: [], topics } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  await expect(page.locator('[data-topic="week"]')).toBeVisible()
  await expect(page.locator('.team-forward')).toHaveCount(0)
})
