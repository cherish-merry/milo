import { expect, test, type Page } from '@playwright/test'

// 启动引导（用户 11-23）：新用户第一次打开时全屏出现——欢迎、接上至少一个运行时（用户自己选，检测不到时说清 PATH 里没有那个命令）、
// 群聊的群主用一个能用的运行时、认识功能、开始使用。场景照同事那台机器：Claude Code 版本太旧，Codex 不在 PATH 里但 ChatGPT 应用里有，
// DeepSeek 能用，Grok 检测不到，默认群主绑在用不了的 Claude Code 上。后端全部 mock。

type Runtime = Record<string, any>
const ready = (id: string, name: string, binary: string): Runtime => ({ id, name, installed: true, available: true, task_capable: true, auth: 'unknown', binary, install: 'manual' })

function scenario() {
  const runtimes: Runtime[] = [
    { id: 'claude-code', name: 'Claude Code', installed: true, available: false, task_capable: true, reason: 'missing_capabilities', version: '1.0.3', binary: 'claude', install: 'managed', install_command: 'curl -fsSL https://claude.ai/install.sh | bash' },
    { id: 'codex', name: 'Codex', installed: false, available: false, task_capable: false, reason: 'not_installed', binary: 'codex', install: 'managed', install_command: 'curl -fsSL https://chatgpt.com/codex/install.sh | sh',
      found_at: '/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex', link_command: 'mkdir -p "$HOME/.local/bin" && ln -s "/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex" "$HOME/.local/bin/codex"' },
    ready('deepseek', 'DeepSeek', 'dsh'),
    { id: 'grok', name: 'Grok', installed: false, available: false, task_capable: false, reason: 'not_installed', binary: 'grok', install: 'manual' },
    { id: 'remote', name: 'Milo Cloud', installed: false, available: false, task_capable: true, reason: 'not_configured' },
  ]
  const owner = { id: 'r-main', name: '主助手', enabled: true, avatar: { glyph: '主', color: 'c1' }, job: '接你的话、拆任务、派给成员、验收结果', binding: { runtime: 'claude-code' }, unavailable: 'Claude Code 版本太旧，缺少 Milo 需要的能力' }
  return { runtimes, owner, tasks: [] as any[], onboarding: {} as Record<string, unknown>, puts: [] as any[], links: [] as string[], roleSaves: [] as any[] }
}
type Scenario = ReturnType<typeof scenario>

async function mockBackend(page: Page, state: Scenario, locale = 'zh-CN', theme = '') {
  await page.addInitScript(([locale, theme]) => { localStorage.clear(); localStorage.setItem('milo.locale', locale); if (theme) localStorage.setItem('milo.theme', theme) }, [locale, theme])
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url()), path = url.pathname, method = route.request().method()
    if (path === '/api/runtimes') return route.fulfill({ json: { default_runtime: 'claude-code', runtimes: state.runtimes, search_dirs: ['~/.local/bin', '/opt/homebrew/bin', '/usr/local/bin', '/usr/bin', '/bin'] } })
    const link = path.match(/^\/api\/runtimes\/([^/]+)\/link$/)
    if (link && method === 'POST') {
      state.links.push(link[1])
      const runtime = state.runtimes.find(item => item.id === link[1])!
      Object.assign(runtime, { installed: true, available: true, task_capable: true, reason: undefined, auth: 'signed_in', version: '0.148.0' }); delete runtime.found_at; delete runtime.link_command
      return route.fulfill({ json: { linked: '~/.local/bin/codex', target: '/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex' } })
    }
    if (path === '/api/settings/onboarding') {
      if (method === 'PUT') { const body = route.request().postDataJSON(); state.puts.push(body); state.onboarding = { completed_at: '2026-11-23T12:00:00Z', runtime: body.runtime }; return route.fulfill({ json: state.onboarding }) }
      return route.fulfill({ json: state.onboarding })
    }
    if (path === '/api/inference') return route.fulfill({ json: { url: '', has_token: false } })
    if (path === '/api/inference/models') return route.fulfill({ json: { configured: false, models: [] } })
    if (path === '/api/tasks' && method === 'GET') return route.fulfill({ json: state.tasks })
    if (path === '/api/roles' && method === 'GET') return route.fulfill({ json: { roles: [state.owner] } })
    if (path === `/api/roles/${state.owner.id}` && method === 'PUT') {
      const body = route.request().postDataJSON(); state.roleSaves.push(body)
      const usable = state.runtimes.find(item => item.id === body.binding.runtime && item.available)
      Object.assign(state.owner, { binding: body.binding, unavailable: usable ? '' : `${body.binding.runtime} 用不了` })
      return route.fulfill({ json: { role: state.owner } })
    }
    if (path === '/api/groups') return route.fulfill({ json: { groups: [] } })
    if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [] } })
    if (path.startsWith('/api/model-settings/') && path.endsWith('/models')) return route.fulfill({ json: { default_model: 'default', models: [{ value: 'default', display_name: 'Default', connection: 'native' }] } })
    return route.fulfill({ json: {} })
  })
}


// 截图前等进场动画（淡入、错峰入场）播完；循环动画（极光、环绕）不等。
async function settle(page: Page) {
  await page.evaluate(() => Promise.all(document.getAnimations().filter(animation => animation.effect?.getComputedTiming().iterations !== Infinity).map(animation => animation.finished.catch(() => undefined))))
}

for (const [width, theme] of [[1440, ''], [1440, 'dark'], [390, '']] as const) test(`新用户走完启动引导 ${width}${theme ? ' ' + theme : ''}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  const state = scenario()
  await mockBackend(page, state, 'zh-CN', theme)
  await page.goto('/')
  const guide = page.getByRole('dialog', { name: 'Milo 启动引导' })
  await expect(guide).toBeVisible()
  await expect(guide.getByRole('heading', { name: '你好，我是 Milo' })).toBeVisible()
  // 欢迎：四个运行时绕着 Milo，检测到能用的（DeepSeek）亮起来。
  await expect(guide.locator('.guide-orbit-chip.is-ready')).toHaveText('DeepSeek')
  await expect(guide.getByRole('status')).toContainText('找到 1 个能用的运行时')
  await settle(page); await page.screenshot({ path: info.outputPath('1-welcome.png') })

  // 运行时：没有预选，「继续」不可点；检测不到的都说清是 PATH 里没有那个命令。
  await guide.getByRole('button', { name: '开始配置' }).click()
  await expect(page.getByRole('heading', { name: '接上至少一个运行时' })).toBeFocused()
  const row = (id: string) => guide.locator(`.onboarding-row[data-runtime="${id}"]`)
  await expect(row('codex')).toContainText('找到了 codex，但它不在 PATH 里')
  await expect(row('grok')).toContainText('PATH 里没有 grok 命令，所以检测不到')
  await expect(row('claude-code')).toContainText('版本太旧')
  await expect(guide.locator('.onboarding-rec')).toHaveCount(0)
  await expect(guide.getByRole('button', { name: /^用 / })).toHaveCount(1)
  await expect(guide.getByRole('button', { name: '继续' })).toBeDisabled()
  // 「检测不到？」讲清机制，列出 Milo 查找命令的目录。
  await guide.getByRole('button', { name: '检测不到？Milo 是这样找运行时的' }).click()
  await expect(guide.locator('.guide-explain-body')).toContainText('PATH 里没有这个命令，就检测不到')
  await expect(guide.locator('.guide-dirs')).toContainText('~/.local/bin')
  // Codex：加入路径 → 链接进 ~/.local/bin → 检测到、能用。
  await row('codex').getByRole('button', { name: '加入路径' }).click()
  await expect(row('codex')).toContainText('ChatGPT.app')
  await expect(row('codex').locator('.onboarding-cmd')).toContainText('ln -s')
  await row('codex').getByRole('button', { name: '帮我加进去' }).click()
  await expect(row('codex').getByRole('button', { name: '用 Codex' })).toBeVisible()
  expect(state.links).toEqual(['codex'])
  await row('codex').getByRole('button', { name: '用 Codex' }).click()
  await expect(row('codex').getByRole('button', { name: '用 Codex' })).toHaveAttribute('aria-pressed', 'true')
  await expect(guide.getByRole('button', { name: '继续' })).toBeEnabled()
  await settle(page); await page.screenshot({ path: info.outputPath('2-runtime.png'), fullPage: true })

  // 群聊：默认群主绑在用不了的 Claude Code 上，说清原因；选 Codex 后存进角色，状态变成能用。
  await guide.getByRole('button', { name: '继续' }).click()
  await expect(page.getByRole('heading', { name: '给群聊配一个能用的群主' })).toBeVisible()
  await expect(guide.locator('.guide-owner-status')).toContainText('群主「主助手」现在用不了：Claude Code 版本太旧')
  const choices = guide.getByRole('radiogroup', { name: '群主用的运行时' })
  await expect(choices.getByRole('radio')).toHaveCount(2)
  await expect(choices.getByRole('radio', { name: /Codex/ })).toContainText('你刚选的')
  await choices.getByRole('radio', { name: /Codex/ }).click()
  await expect(guide.locator('.guide-owner-status')).toContainText('群主「主助手」用 Codex，拉群可以直接开始')
  await expect(choices.getByRole('radio', { name: /Codex/ })).toHaveAttribute('aria-checked', 'true')
  expect(state.roleSaves.at(-1).binding).toEqual({ runtime: 'codex', model: '', effort: '' })
  await settle(page); await page.screenshot({ path: info.outputPath('3-group.png'), fullPage: true })

  // 功能：六张卡片；开始使用 → 记下用户选的运行时，引导关掉，新任务用 Codex。
  await guide.getByRole('button', { name: '继续' }).click()
  await expect(guide.locator('.guide-cards li')).toHaveCount(5)
  await settle(page); await page.screenshot({ path: info.outputPath('4-features.png'), fullPage: true })
  await guide.getByRole('button', { name: '开始使用 Milo' }).click()
  await expect(guide).toHaveCount(0)
  expect(state.puts).toEqual([{ runtime: 'codex' }])
  expect(await page.evaluate(() => localStorage.getItem('milo.task.draft.runtime'))).toBe('codex')
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).toContainText('Codex')
})

test('老用户（已经有任务）不弹启动引导；「先看看界面」关掉引导但不算完成', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const old = scenario()
  old.tasks = [{ id: 't1', goal: '旧任务', name: '旧任务', runtime: 'deepseek', status: 'completed', session: '', created_at: '2026-11-20T00:00:00Z', updated_at: '2026-11-20T00:00:00Z', events: [], plan: [] }]
  await mockBackend(page, old)
  await page.goto('/')
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).toBeVisible()
  await expect(page.locator('.startup-guide')).toHaveCount(0)

  // 新用户另开一个页面（不在原页面上换模拟数据再重载，免得旧请求和新路由交错）。
  // 先关掉老用户的页面：同一个上下文共用本地存储，它还开着会往里写自己的选择。
  const context = page.context()
  await page.close()
  const fresh = scenario()
  const second = await context.newPage()
  await second.setViewportSize({ width: 1440, height: 900 })
  await mockBackend(second, fresh)
  await second.goto('/')
  await expect(second.locator('.startup-guide')).toBeVisible()
  await second.getByRole('button', { name: '先看看界面' }).click()
  await expect(second.locator('.startup-guide')).toHaveCount(0)
  // 关掉引导不替用户选运行时、也不算完成：还能用的 DeepSeek 没被自动选上，引导下次还会弹。
  await second.waitForTimeout(500)
  expect(fresh.puts).toEqual([])
  expect(await second.evaluate(() => localStorage.getItem('milo.task.draft.runtime'))).not.toBe('deepseek')
})
