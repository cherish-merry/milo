import { test, expect } from '@playwright/test'

// 群聊任务卡（用户 12-03）：卡片下直接露出最近两条对话和一个小输入框，就地接着聊；
// 点卡片在右侧滑出这个话题的完整对话（侧方卡片），点「打开任务」才进任务页；没有「N 条消息」「全部对话」这类按钮。
for (const width of [1440, 390]) test(`群聊任务卡：卡下最近对话、点卡片开侧方卡片 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'chat') })
  const now = new Date().toISOString(), earlier = new Date(Date.now() - 600_000).toISOString()
  const roles = [
    { id: 'g', name: 'G', enabled: true, avatar: { glyph: 'G', color: 'c1' }, job: '群主', binding: { runtime: 'claude' } },
    { id: 'c', name: 'C', enabled: true, avatar: { glyph: 'C', color: 'c3' }, job: '整理', binding: { runtime: 'codex' } },
  ]
  const group = { id: 'g1', name: '日常工作', owner: { runtime: 'claude' }, owner_role: 'g', members: ['c'], chat_task: 'chat', created_at: now, updated_at: now }
  const chat = { id: 'chat', name: '日常工作', goal: '日常工作', mode: 'chat', group_id: 'g1', status: 'completed', session: '', created_at: earlier, updated_at: now, plan: [], events: [
    { seq: 1, kind: 'user', time: earlier, text: '把这三个月的工作整理一下' },
    { seq: 2, kind: 'proposal', time: earlier, text: '已开「三月工作整理」，交给 C，写成可直接粘贴的 Markdown。' },
    { seq: 3, kind: 'group_task', time: earlier, origin: { kind: 'task', id: 'work', title: '三月工作整理' } },
  ] }
  const tasks = [chat, { id: 'work', name: '三月工作整理', goal: '三月工作整理', group_id: 'g1', status: 'completed', session: '', created_at: earlier, updated_at: now, events: [], plan: [{ id: 'n1', status: 'completed', summary: '', evidence: [] }] }]
  const message = (key: string, who: string, text: string, extra = {}) => ({ key, at: earlier, who, text, task_id: 'work', ...extra })
  const topics = { work: [
    message('m1', 'member', '先按飞书项目列了 12 项，缺 9 月的聊天记录。', { name: 'C', glyph: 'C', color: 'c3' }),
    message('m2', 'you', '9 月的不用管，只要 10–12 月。'),
    message('m3', 'member', '整理好了，按项目分了 4 组，共 23 条。', { name: 'C', glyph: 'C', color: 'c3' }),
    message('m4', 'you', '第二组再按月份排一下。'),
  ] }
  const posts: { path: string; body: unknown }[] = []
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (route.request().method() === 'POST') { posts.push({ path, body: route.request().postDataJSON() }); return route.fulfill({ json: { accepted: true, delivered: true } }) }
    if (path === '/api/tasks') return route.fulfill({ json: tasks })
    if (path === '/api/groups') return route.fulfill({ json: { groups: [group] } })
    if (path === '/api/roles') return route.fulfill({ json: { roles } })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/chat') return route.fulfill({ json: { task: chat, active: false, inbox: [], topics } })
    const one = path.match(/^\/api\/tasks\/([^/]+)$/)
    if (one) { const task = tasks.find(item => item.id === one[1]); return task ? route.fulfill({ json: { task, active: false } }) : route.fulfill({ status: 404, json: { error: 'not found' } }) }
    return route.fulfill({ json: {} })
  })
  await page.goto('/')

  // 卡片下：只露最近两条，没有「N 条消息」那一行，也没有多余按钮。
  const topic = page.locator('[data-topic="work"]')
  const inline = topic.locator('.team-thread .team-reply')
  await expect(inline).toHaveCount(2)
  await expect(inline.first()).toContainText('整理好了，按项目分了 4 组')
  await expect(inline.nth(1)).toContainText('第二组再按月份排一下')
  await expect(topic.getByText(/条消息/)).toHaveCount(0)
  await expect(topic.locator('.team-thread button:not([type=submit])')).toHaveCount(0)

  // 提示语是口语，不说开任务、转给谁。
  await expect(page.locator('.composer textarea')).toHaveAttribute('placeholder', '有什么想做的，跟 G 说…')
  const quick = topic.getByRole('textbox', { name: '接着聊「三月工作整理」' })
  await expect(quick).toHaveAttribute('placeholder', '接着聊这件事…')
  await page.screenshot({ path: info.outputPath(`topic-inline-${width}.png`) })

  // 卡片下的输入框：发出去的话进这个任务。
  await quick.fill('标题也加上月份')
  await quick.press('Enter')
  await expect.poll(() => posts.at(-1)).toEqual({ path: '/api/tasks/chat/relay', body: { target: 'work', message: '标题也加上月份' } })
  await expect(quick).toHaveValue('')

  // 点卡片：右侧滑出完整对话；宽屏时群聊让出一栏，不被盖住。
  const card = topic.locator('.team-task-card-main')
  await card.click()
  const side = page.getByRole('complementary', { name: '「三月工作整理」的对话' })
  await expect(side).toBeVisible()
  await expect(side.locator('.team-reply')).toHaveCount(4)
  await expect(card).toHaveAttribute('aria-expanded', 'true')
  await expect(topic.locator('.team-task-card')).toHaveClass(/is-selected/)
  await page.waitForTimeout(450)
  if (width > 1100) {
    const sideBox = (await side.boundingBox())!, listBox = (await page.locator('.message-list').boundingBox())!
    expect(listBox.x + listBox.width).toBeLessThanOrEqual(sideBox.x)
  }
  await page.screenshot({ path: info.outputPath(`topic-side-${width}.png`) })

  // 侧方卡片里的输入框也发到这个任务。
  const sideInput = side.getByRole('textbox')
  await expect(sideInput).toHaveAttribute('placeholder', '接着聊…')
  await sideInput.fill('好的，辛苦')
  await sideInput.press('Enter')
  await expect.poll(() => posts.at(-1)).toEqual({ path: '/api/tasks/chat/relay', body: { target: 'work', message: '好的，辛苦' } })

  // 收回：✕、Esc、再点一次卡片。
  await side.getByRole('button', { name: '关闭' }).click()
  await expect(side).toHaveCount(0)
  if (width > 800) {
    await card.click(); await expect(side).toBeVisible()
    await page.keyboard.press('Escape'); await expect(side).toHaveCount(0)
    await card.click(); await expect(side).toBeVisible()
    await card.click(); await expect(side).toHaveCount(0)
  }

  // 「打开任务」才是进任务页：不开侧方卡片。
  await topic.getByRole('button', { name: '打开任务' }).click()
  await expect(side).toHaveCount(0)
  await expect(page.locator('.task-header h1')).toContainText('三月工作整理')
})
