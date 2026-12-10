import { test, expect, type Page } from '@playwright/test'
import type { Task, TaskQuestion } from '../src/task/model'

// 问题卡：Agent 运行中的提问（一次多道题，答完一起提交）、离线提问的回答作为新消息、过时提问可忽略。
async function mock(page: Page, task: Task, active: boolean, questions: TaskQuestion[], answered: (path: string, body: unknown) => unknown) {
  await page.addInitScript(id => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', id) }, task.id)
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (route.request().method() === 'POST') return route.fulfill({ json: answered(path, route.request().postDataJSON()) })
    if (path.endsWith('/questions')) return route.fulfill({ json: questions })
    return route.fulfill({ json: path === '/api/tasks' ? [{ ...task, pending_questions: questions.length }] : { task, active } })
  })
}
const noOverflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)

for (const width of [1440, 390]) test(`运行中提问逐题回答 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  const task: Task = { id: 't', goal: '小游戏', session: 's', status: 'running', created_at: '', updated_at: '', plan: [], events: [] }
  const questions: TaskQuestion[] = [{ id: 'q-live', created_at: '', questions: [
    { id: 'q1', header: '平台', question: '在哪个平台运行？', options: [{ label: '浏览器', description: '便于分享，打开链接就能玩' }, { label: '桌面' }] },
    { id: 'q2', header: '操作', question: '使用什么操作方式？', multi: true, allow_other: true, options: [{ label: '键盘' }, { label: '触屏' }] },
  ] }]
  const posts: unknown[] = []
  await mock(page, task, true, questions, (path, body) => {
    expect(path).toBe('/api/tasks/t/questions/q-live/answer')
    posts.push(body); questions.length = 0
    return { accepted: true, skipped: false }
  })
  await page.goto('/')
  const card = page.getByLabel('待回答的问题')
  await expect(card).toContainText('在哪个平台运行？')
  await expect(card).toContainText('便于分享，打开链接就能玩')
  await expect(card).not.toContainText(/推荐|建议/)
  await expect(card).not.toContainText('使用什么操作方式？')
  // 单选题的选项是按钮，点一项就是回答（用户 11-30：又能选又能输入看不懂）。
  const browser = card.getByRole('button', { name: /浏览器/ })
  await expect(card.getByRole('radio')).toHaveCount(0)
  await expect(card).toContainText('点一项就是回答')
  // 卡片里没有提交、跳过按钮（用户 11-30）：右上角关闭即跳过，下面输入框的发送键就是提交。
  await expect(card.getByRole('button', { name: /提交|下一题|^跳过$/ })).toHaveCount(0)
  await expect(card.getByRole('button', { name: '跳过这个问题' })).toBeVisible()
  // 只能选的单选题不占用输入框。
  await expect(page.locator('.composer-flow-chip.is-target')).toHaveCount(0)
  expect(await noOverflow(page)).toBe(true)
  await card.screenshot({ animations: 'disabled', path: info.outputPath(`question-live-${width}.png`) })
  await browser.click()
  expect(posts).toHaveLength(0)
  await expect(card).toContainText('使用什么操作方式？')
  await expect(card).toContainText('可多选')
  await card.getByRole('checkbox', { name: '键盘' }).check()
  // 没有「其他」选项：自填的答案直接在下面的输入框写，发送即提交（用户 11-30）。
  await expect(card.getByRole('checkbox', { name: /其他/ })).toHaveCount(0)
  await expect(card.getByRole('textbox')).toHaveCount(0)
  await expect(card).toContainText('勾好后按下面的发送提交；也可以直接在输入框写')
  // 回到上一题再点一次，回到这题时已勾的仍在。
  await card.getByRole('button', { name: '上一题' }).click()
  await card.getByRole('button', { name: /浏览器/ }).click()
  await expect(card.getByRole('checkbox', { name: '键盘' })).toBeChecked()
  const composer = page.locator('.composer textarea')
  await expect(composer).toHaveAttribute('placeholder', '写你的回答，发送即提交…')
  await expect(page.locator('.composer-flow-chip.is-target')).toContainText('回答「使用什么操作方式？」')
  await composer.fill('手柄')
  expect(await noOverflow(page)).toBe(true)
  await page.screenshot({ animations: 'disabled', path: info.outputPath(`question-multi-${width}.png`) })
  expect(posts).toHaveLength(0)
  await composer.press('Enter')
  await expect.poll(() => posts).toEqual([{ answers: { q1: ['浏览器'], q2: ['键盘', '手柄'] }, skipped: false }])
  await expect(card).toHaveCount(0)
})

for (const width of [1440, 390]) test(`离线提问回答后作为新消息 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  const task: Task = { id: 'o', goal: '部署站点', session: 's', status: 'completed', created_at: '', updated_at: '', plan: [], events: [{ seq: 1, kind: 'user', time: '', text: '部署站点' }] }
  const questions: TaskQuestion[] = [{ id: 'q-off', created_at: '', offline: true, questions: [
    { id: 'region', question: '部署到哪个区域？', options: [{ label: '华东' }, { label: '华北' }] },
    { id: 'key', header: '密钥', question: '请提供部署用的访问密钥', secret: true },
  ] }]
  const posts: unknown[] = []
  await mock(page, task, false, questions, (path, body) => {
    expect(path).toBe('/api/tasks/o/questions/q-off/answer')
    posts.push(body); questions.length = 0
    const text = '关于「部署到哪个区域？」，我的回答是：华东'
    return { task: { ...task, status: 'running', events: [...task.events, { seq: 2, kind: 'user', time: '', text }] }, active: true }
  })
  await page.goto('/')
  const card = page.getByLabel('待回答的问题')
  await expect(card).toContainText('这一轮已结束，回答后会作为新消息发送')
  await card.getByRole('button', { name: '华东' }).click()
  const secret = card.getByLabel('你的回答')
  await expect(secret).toHaveAttribute('type', 'password')
  await secret.fill('sk-test')
  expect(await noOverflow(page)).toBe(true)
  await card.screenshot({ animations: 'disabled', path: info.outputPath(`question-offline-${width}.png`) })
  await secret.press('Enter')
  await expect.poll(() => posts).toEqual([{ answers: { region: ['华东'], key: ['sk-test'] }, skipped: false }])
  await expect(card).toHaveCount(0)
  // 返回的快照直接采用：新消息出现在对话里。
  await expect(page.locator('.user-message').filter({ hasText: '我的回答是：华东' })).toHaveCount(1)
})

for (const width of [1440, 390]) test(`过时提问可以忽略 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  const task: Task = { id: 'st', goal: '整理文档', session: 's', status: 'completed', created_at: '', updated_at: '', plan: [], events: [] }
  const questions: TaskQuestion[] = [{ id: 'q-old', created_at: '', offline: true, stale: true, questions: [{ id: 'q1', question: '文档用中文还是英文？', options: [{ label: '中文' }, { label: '英文' }] }] }]
  const posts: unknown[] = []
  await mock(page, task, false, questions, (_, body) => { posts.push(body); questions.length = 0; return { accepted: true, skipped: true } })
  await page.goto('/')
  const card = page.getByLabel('待回答的问题')
  await expect(card).toHaveClass(/is-stale/)
  await expect(card).toContainText('这个问题可能已不需要回答')
  await expect(card.getByRole('button', { name: '跳过这个问题' })).toHaveCount(0)
  await card.screenshot({ animations: 'disabled', path: info.outputPath(`question-stale-${width}.png`) })
  await card.getByRole('button', { name: '忽略这个问题' }).click()
  await expect.poll(() => posts).toEqual([{ answers: {}, skipped: true }])
  await expect(card).toHaveCount(0)
})

for (const width of [1440, 390]) test(`提问显示在执行步骤里 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 1000 })
  const ask = { Kind: 'tool_use', Tool: 'AskUser', ToolUseID: 'call-ask', Summary: '平台 等 2 个问题' }
  const task: Task = { id: 'act', goal: '小游戏', session: 's', status: 'running', created_at: '', updated_at: '', plan: [], events: [
    { seq: 1, kind: 'user', time: '2026-11-17T06:00:00Z', text: '讨论一下' },
    { seq: 2, kind: 'started', time: '2026-11-17T06:00:00Z' },
    { seq: 3, kind: 'progress', time: '2026-11-17T06:00:01Z', progress: { Kind: 'tool_use', Tool: 'command_execution', ToolUseID: 'cmd-1', Summary: 'ls' } as never },
    { seq: 4, kind: 'progress', time: '2026-11-17T06:00:02Z', progress: { Kind: 'tool_result', Tool: 'command_execution', ToolUseID: 'cmd-1', Detail: 'a.txt' } as never },
    { seq: 5, kind: 'progress', time: '2026-11-17T06:00:03Z', progress: ask as never },
  ] }
  let active = true
  await mock(page, task, true, [], () => ({}))
  await page.unroute('**/api/**')
  await page.route('**/api/**', route => route.fulfill({ json: new URL(route.request().url()).pathname === '/api/tasks' ? [task] : new URL(route.request().url()).pathname.endsWith('/questions') ? [] : { task, active } }))
  await page.goto('/')
  // 等待回答时，执行过程的标题直接说明在等你。
  await expect(page.locator('.activity-primary')).toHaveText('等待你回答')
  await expect(page.locator('.activity-arg').first()).toHaveText('平台 等 2 个问题')
  // 回答后这一步完成，展开能看到名称「提问」和回答摘要（保密题已遮住）。
  task.events.push({ seq: 6, kind: 'progress', time: '2026-11-17T06:00:20Z', progress: { Kind: 'tool_result', Tool: 'AskUser', ToolUseID: 'call-ask', Detail: '「平台」：浏览器\n「密钥」：••••••' } as never }, { seq: 7, kind: 'completed', time: '2026-11-17T06:00:30Z', text: '好的' })
  task.status = 'completed'; active = false
  await expect(page.locator('.activity-primary')).toHaveText('已完成 2 步操作', { timeout: 10000 })
  await page.locator('.activity-primary').click()
  const step = page.locator('.activity-tool').filter({ hasText: '提问' })
  await expect(step).toHaveCount(1)
  await expect(step).toContainText('平台 等 2 个问题')
  await step.locator('.activity-line').click()
  await expect(step).toContainText('「平台」：浏览器')
  await expect(step).not.toContainText('sk-')
  await page.locator('.task-chat, main').first().screenshot({ animations: 'disabled', path: info.outputPath(`question-step-${width}.png`) })
})

test('带图回答被拦下的提示：去掉图片就消失；问题没了也消失', async ({ page }) => {
  const task: Task = { id: 't', goal: '小游戏', session: 's', status: 'running', created_at: '', updated_at: '', plan: [], events: [] }
  const questions: TaskQuestion[] = [{ id: 'q', created_at: '', questions: [{ id: 'q1', header: '名字', question: '叫什么名字？', allow_other: true, options: [] }] }]
  await mock(page, task, true, questions, () => ({ accepted: true, skipped: false }))
  await page.goto('/')
  const composer = page.locator('.composer textarea'), alert = page.getByText('回答只能是文字')
  await expect(composer).toHaveAttribute('placeholder', '写你的回答，发送即提交…')
  const image = { name: 'a.png', mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64') }
  const attach = async () => { await page.locator('.composer input[type=file]').first().setInputFiles(image); await composer.fill('看图'); await composer.press('Enter'); await expect(alert).toBeVisible() }
  await attach()
  await page.locator('.composer').getByRole('button', { name: /移除|删除/ }).first().click()
  await expect(alert).toHaveCount(0)
  await attach()
  questions.length = 0
  await expect(composer).not.toHaveAttribute('placeholder', '写你的回答，发送即提交…', { timeout: 15000 })
  await expect(alert).toHaveCount(0)
})
