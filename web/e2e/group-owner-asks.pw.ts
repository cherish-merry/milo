import { test, expect } from '@playwright/test'

// 成员的提问在群主手上时（via owner），任务页和群聊都不出现成员原话，只有群主自己的提问（用户 12-07：同一件事问两遍、成员的话看不懂）；
// 群主漏答、问题交给用户后才显示成员原话。
for (const width of [1440, 390]) for (const held of [true, false]) test(`成员提问${held ? '在群主手上时不露原话' : '交给用户后显示'} ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { for (const app of ['milo', 'wedesk', 'weflow']) { localStorage.setItem(`${app}.locale`, 'zh-CN'); localStorage.setItem(`${app}.task.selected`, 'work') } })
  const now = new Date().toISOString(), raw = '哪条现有规则允许指定人员通过工具箱代测试账号操作？'
  const roles = [
    { id: 'g', name: 'G', enabled: true, avatar: { glyph: 'G', color: 'c1' }, job: '群主', binding: { runtime: 'claude' } },
    { id: 'c', name: 'gpt', enabled: true, avatar: { glyph: 'g', color: 'c3' }, job: '开发', binding: { runtime: 'codex' } },
  ]
  const group = { id: 'g1', name: '开发工作', owner: { runtime: 'claude' }, owner_role: 'g', members: ['c'], chat_task: 'chat', created_at: now, updated_at: now }
  const work = { id: 'work', name: '破产求助造数', goal: '破产求助造数', group_id: 'g1', status: 'running', session: '', created_at: now, updated_at: now, plan: [{ id: 'n1', status: 'in_progress', summary: '', evidence: [] }], events: [
    { seq: 1, kind: 'user', time: now, text: '破产求助怎么挂了' },
    { seq: 2, kind: 'user', time: now, origin: { kind: 'member', id: 'c', title: 'gpt', trigger: 'member_question' }, text: `【成员提问】gpt（做「恢复破产求助」）问：\n- ${raw}\n  - 选项「尚无对应规则」\n它在等答案，先处理这件。在 task.json 顶层写 messages。` },
  ] }
  const chat = { id: 'chat', name: '开发工作', goal: '开发工作', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: now, updated_at: now, plan: [], events: [] }
  const inbox = [{ kind: 'question', ...(held ? { via: 'owner' } : {}), role: 'c', name: 'gpt', glyph: 'g', color: 'c3', task_id: 'child', parent_id: 'work', parent_name: '破产求助造数', node: '恢复破产求助', since: now, question: { id: 'q1', created_at: now, questions: [{ id: 'k', question: raw, allow_other: true, options: [{ label: '尚无对应规则' }] }] } }]
  const own = held ? [{ id: 'o1', created_at: now, questions: [{ id: 'o', question: '修好后，能打开工具箱的人都能操作测试服账号，可以吗？我建议先加登录限制，因为现在不登录也能打开。', allow_other: true, options: [{ label: '先加登录限制', description: '要找运维配合，这期间破产求助用不了。' }, { label: '直接修好发布', description: '马上恢复，但谁能打开谁就能用。' }] }] }] : []
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/tasks') return route.fulfill({ json: [chat, work] })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path === '/api/tasks/work/questions') return route.fulfill({ json: own })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/work') return route.fulfill({ json: { task: work, active: held, inbox, questions: own } })
    if (path === '/api/tasks/chat') return route.fulfill({ json: { task: chat, active: false, inbox: [], topics: {} } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const row = page.locator('.team-fold', { hasText: '问了群主' })
  await expect(row).toBeVisible()
  await expect(page.getByText('task.json')).toHaveCount(0)
  if (held) {
    await expect(page.getByText('能打开工具箱的人都能操作测试服账号').first()).toBeVisible()
    await expect(page.getByText(raw)).toHaveCount(0)
    await page.screenshot({ path: info.outputPath(`owner-asks-${width}.png`) })
    // 想看原话点开那一行；写给群主的处理说明不给用户看。
    await row.locator('.team-fold-head').click()
    await expect(row).toContainText(raw)
    await expect(row).not.toContainText('task.json')
  } else await expect(page.getByText(raw).first()).toBeVisible()
})
