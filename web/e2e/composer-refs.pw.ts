import { test, expect } from '@playwright/test'

// 输入框打 / 引用技能（可多选）：选中的成芯片，随消息发出；发出的消息里引用也画成芯片。目录不能引用（用户 12-04 去掉）。
for (const width of [1440, 390]) test(`输入框用 / 引用技能 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 't1') })
  const now = new Date().toISOString()
  const own = { id: 'w0', name: 'milo', path: '/Users/me/code/milo', updated_at: now }
  const skills = [
    { id: 'weekly-report', name: 'weekly-report', description: '写周报', source: 'agents', path: '/Users/me/.agents/skills/weekly-report/SKILL.md', runtimes: ['claude-code'] },
    { id: 'pdf', name: 'pdf', description: '处理 PDF 文件', source: 'claude-code', path: '/Users/me/.claude/skills/pdf/SKILL.md', runtimes: ['claude-code'] },
    ...Array.from({ length: 50 }, (_, i) => ({ id: `extra-${i}`, name: `extra-${i}`, description: '其他技能', source: 'agents', path: `/x/${i}/SKILL.md`, runtimes: [] })),
  ]
  const events: Record<string, unknown>[] = [{ seq: 1, time: now, kind: 'user', text: '整理官网' }, { seq: 2, time: now, kind: 'proposal', text: '好的' }]
  const task = () => ({ id: 't1', name: '整理官网', goal: '整理官网', status: 'completed', session: 's', workspace: own, runtime: 'claude-code', created_at: now, updated_at: now, plan: [], events })
  const posts: Record<string, unknown>[] = []
  await page.route('**/api/**', route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (path === '/api/tasks/t1/messages') {
      const body = request.postDataJSON()
      posts.push(body)
      events.push({ seq: 3, time: now, kind: 'user', text: `${body.message}\n\n〔引用〕\n技能 weekly-report：按这个技能做（说明在 \`/Users/me/.agents/skills/weekly-report/SKILL.md\`）\n技能 pdf：按这个技能做（说明在 \`/Users/me/.claude/skills/pdf/SKILL.md\`）` })
      return route.fulfill({ status: 202, json: { started: true } })
    }
    if (path === '/api/skills') return route.fulfill({ json: { skills, roots: [] } })
    if (path === '/api/tasks') return route.fulfill({ json: [task()] })
    if (path.endsWith('/questions') || path.endsWith('/permissions')) return route.fulfill({ json: [] })
    if (path === '/api/tasks/t1') return route.fulfill({ json: { task: task(), active: false } })
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const input = page.getByRole('textbox', { name: /输入|消息|目标|想/ }).last()
  await input.click()

  // 打 / 只有技能，最多 40 个。
  await input.fill('参考一下 /')
  const menu = page.getByRole('listbox', { name: '引用技能' })
  await expect(menu).toBeVisible()
  await expect(menu.getByText('目录', { exact: true })).toHaveCount(0)
  await expect(menu.getByRole('option')).toHaveCount(40)
  await page.screenshot({ path: info.outputPath(`composer-refs-menu-${width}.png`) })

  // 输入字筛选，回车选中；再选一个（点击）。
  await input.pressSequentially('week')
  await expect(menu.getByRole('option')).toHaveCount(1)
  await input.press('Enter')
  await expect(input).toHaveValue('参考一下 ')
  await input.pressSequentially('/pdf')
  await menu.getByRole('option', { name: /pdf/ }).click()
  const chips = page.locator('.composer-refs-chips .message-ref')
  await expect(chips).toHaveText(['weekly-report', 'pdf'])
  // 选过的不再出现；没有匹配就不弹（路径照常打）。
  await input.pressSequentially('/tmp')
  await expect(menu).toHaveCount(0)
  for (let i = 0; i < 4; i++) await input.press('Backspace')
  await page.screenshot({ path: info.outputPath(`composer-refs-chips-${width}.png`) })

  await page.getByRole('button', { name: '移除 pdf' }).click()
  await expect(chips).toHaveCount(1)
  await input.pressSequentially('/pdf')
  await input.press('Tab')
  await expect(chips).toHaveCount(2)

  await input.press('Enter')
  await expect.poll(() => posts.length).toBe(1)
  expect(posts[0].message).toBe('参考一下')
  expect(posts[0].refs).toEqual({ skills: ['weekly-report', 'pdf'] })
  await expect(chips).toHaveCount(0)

  const bubble = page.locator('.user-message').filter({ hasText: '参考一下' })
  await expect(bubble.locator('.message-ref')).toHaveText(['weekly-report', 'pdf'], { timeout: 10000 })
  await expect(bubble).not.toContainText('〔引用〕')
  await page.screenshot({ path: info.outputPath(`composer-refs-sent-${width}.png`) })
})
