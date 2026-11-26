import { expect, test, type Page } from '@playwright/test'

// 首次启动引导（docs/onboarding.md）：新任务页的就绪卡、安装 / 登录的状态机、就绪即结束并回到带示例的新任务页、之后启动的失效提示。
// 后端全部 mock：/api/runtimes 按轮询次数推进安装、登录的状态，和真实后端一样只在动作结束后翻状态。

type Runtime = Record<string, any>
type State = { runtimes: Runtime[]; inference: Record<string, unknown>; onboarding: Record<string, unknown>; ticks: Record<string, number>; needsCode: boolean; failInstall: boolean; created: any[]; logs: string[] }

const notInstalled = (id: string, name: string): Runtime => ({ id, name, installed: false, available: false, task_capable: false, reason: 'not_installed', auth: 'unknown', install: id === 'claude-code' || id === 'codex' ? 'managed' : 'manual', install_command: id === 'claude-code' ? 'curl -fsSL https://claude.ai/install.sh | bash' : id === 'codex' ? 'curl -fsSL https://chatgpt.com/codex/install.sh | sh' : undefined, login_command: id === 'claude-code' ? 'claude auth login' : `${id} login` })
const installed = (id: string, name: string, auth: 'signed_in' | 'login_required', account?: string): Runtime => ({ ...notInstalled(id, name), installed: true, available: true, task_capable: true, reason: undefined, version: '2.1.3', auth, account })
const allMissing = () => [notInstalled('claude-code', 'Claude Code'), notInstalled('codex', 'Codex'), notInstalled('grok', 'Grok'), notInstalled('deepseek', 'DeepSeek'), { id: 'remote', name: 'Milo Cloud', installed: false, available: false, task_capable: true, reason: 'not_configured' }]

function newState(overrides: Partial<State> = {}): State {
  return { runtimes: allMissing(), inference: { available: true, connected: false, has_token: false }, onboarding: {}, ticks: {}, needsCode: true, failInstall: false, created: [], logs: [], ...overrides }
}

// 每次 GET /api/runtimes 推进一步：安装两次轮询后装好（变成“已安装 · 未登录”），登录一次轮询后有链接、两次后要代码（或三次后成功）。
function advance(state: State) {
  for (const runtime of state.runtimes) {
    const action = runtime.action
    if (!action || action.state !== 'running') continue
    const tick = (state.ticks[runtime.id] = (state.ticks[runtime.id] || 0) + 1)
    if (action.kind === 'install') {
      if (tick < 2) continue
      if (state.failInstall) { runtime.action = { ...action, state: 'failed', exit_code: 1, last_line: 'curl: (6) Could not resolve host: claude.ai' }; continue }
      Object.assign(runtime, installed(runtime.id, runtime.name, 'login_required'))
      delete runtime.action
    } else {
      if (tick >= 1) action.url = 'https://example.com/oauth?x=1'
      if (state.needsCode) { if (tick >= 2) action.needs_code = true }
      else if (tick >= 3) { Object.assign(runtime, installed(runtime.id, runtime.name, 'signed_in', 'cherish@example.com')); delete runtime.action }
    }
  }
}

async function mockBackend(page: Page, state: State) {
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN') })
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url()), path = url.pathname, method = route.request().method()
    if (path === '/api/runtimes') { advance(state); return route.fulfill({ json: { default_runtime: 'claude-code', runtimes: state.runtimes } }) }
    const action = path.match(/^\/api\/runtimes\/([^/]+)\/(install|login|action\/code|action\/log|action)$/)
    if (action) {
      const [, id, what] = action, runtime = state.runtimes.find(item => item.id === id)!
      if (what === 'install' || what === 'login') {
        if (state.runtimes.some(item => item.action?.state === 'running')) return route.fulfill({ status: 409, json: { error: 'another install or login is still running' } })
        state.logs.push(`${id}:${what}`)
        runtime.action = { kind: what, state: 'running', command: what === 'install' ? runtime.install_command : runtime.login_command, started_at: '2026-11-20T00:00:00Z' }
        state.ticks[id] = 0
        return route.fulfill({ json: runtime.action })
      }
      if (what === 'action' && method === 'DELETE') { delete runtime.action; return route.fulfill({ status: 204, body: '' }) }
      if (what === 'action/code') {
        const code = route.request().postDataJSON().code
        if (code === 'abc') { Object.assign(runtime, installed(runtime.id, runtime.name, 'signed_in', 'cherish@example.com')); delete runtime.action }
        return route.fulfill({ json: runtime.action || {} })
      }
      if (what === 'action/log') return route.fulfill({ contentType: 'text/plain', body: `$ ${runtime.install_command}\ncurl: (6) Could not resolve host: claude.ai\n[exit: exit status 1]\n` })
    }
    if (path === '/api/settings/onboarding') {
      if (method === 'DELETE') { state.onboarding = {}; return route.fulfill({ status: 204, body: '' }) }
      if (method === 'PUT') { state.onboarding = { completed_at: '2026-11-20T08:12:00Z', runtime: route.request().postDataJSON().runtime }; return route.fulfill({ json: state.onboarding }) }
      return route.fulfill({ json: state.onboarding })
    }
    if (path === '/api/inference') return route.fulfill({ json: state.inference })
    if (path === '/api/inference/auth') return route.fulfill({ json: { google: true, token: true } })
    if (path === '/api/inference/models') return route.fulfill({ json: { configured: false, models: [] } })
    if (path === '/api/account') return route.fulfill({ json: { signed_in: false } })
    if (path === '/api/settings/features') return route.fulfill({ json: { outcomes: false } })
    if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [] } })
    if (path.startsWith('/api/model-settings/')) return route.fulfill({ json: { default_model: 'default', models: [{ value: 'default', display_name: 'Default (recommended)' }] } })
    if (path === '/api/tasks' && method === 'POST') {
      const body = route.request().postDataJSON()
      state.created.push(body)
      state.onboarding = { completed_at: '2026-11-20T08:12:00Z', runtime: body.runtime }
      const task = { id: 'first', goal: body.goal, runtime: body.runtime, status: 'paused', session: 'mock', created_at: '', updated_at: '', plan: [], events: [{ seq: 1, time: '', kind: 'user', text: body.goal }] }
      return route.fulfill({ status: 201, json: { task, active: false } })
    }
    if (path === '/api/tasks/first') return route.fulfill({ json: { task: { id: 'first', goal: 'x', runtime: 'claude-code', status: 'paused', session: 'mock', created_at: '', updated_at: '', plan: [], events: [] }, active: false } })
    // 这些用例测的是新任务页里的就绪卡。还没有任务的新用户现在先看到全屏启动引导（e2e/startup-guide.pw.ts，同一套行），
    // 就绪卡留给已经有任务的老用户和在引导里点了「先看看界面」的人；这里给一条旧任务，走老用户这条路。
    if (path === '/api/tasks') return route.fulfill({ json: [{ id: 'old', goal: '以前的任务', name: '以前的任务', runtime: 'codex', status: 'completed', session: '', created_at: '2026-11-01T00:00:00Z', updated_at: '2026-11-01T00:00:00Z', plan: [], events: [] }] })
    return route.fulfill({ json: [] })
  })
}

const card = (page: Page) => page.getByRole('region', { name: '开始之前' })
const row = (page: Page, id: string) => card(page).locator(`.onboarding-row[data-runtime="${id}"]`)

test('首次启动：本机什么都没有，装好 Claude Code 并登录，就绪后引导结束', async ({ page }, info) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const state = newState()
  await mockBackend(page, state)
  await page.goto('/')
  // 有内置服务地址：推理服务排第一并推荐，唯一的主按钮是“登录”；本机运行时一行一个，按钮是“安装”。
  await expect(card(page)).toBeVisible()
  const rows = card(page).locator('.onboarding-row')
  await expect(rows.nth(0)).toHaveAttribute('data-runtime', 'remote')
  await expect(rows.nth(0).locator('.onboarding-rec')).toHaveText('推荐')
  await expect(rows.nth(0).getByRole('button', { name: '登录' })).toHaveClass(/is-primary/)
  await expect(rows.nth(1)).toHaveAttribute('data-runtime', 'claude-code')
  await expect(rows.nth(1).getByRole('button', { name: '安装' })).not.toHaveClass(/is-primary/)
  await expect(rows).toHaveCount(3)
  // Grok、DeepSeek 收在“更多运行时”里。
  await expect(card(page).getByRole('button', { name: /更多运行时/ })).toBeVisible()
  // 输入框能打草稿，发送不可用并说明原因；模型选择器显示同一个状态。
  const textbox = page.getByRole('textbox')
  await expect(textbox).toHaveAttribute('placeholder', '接上运行时后就能发消息')
  await textbox.fill('草稿先放着')
  await expect(page.getByRole('button', { name: '发送', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).toContainText('还没有可用的运行时')
  // 截图对照原型：等行的错峰入场动画走完。
  await page.waitForTimeout(600)
  await page.screenshot({ path: info.outputPath('a-empty.png') })

  // 点“安装”：面板说明做什么、装到哪，命令原样给出。
  await row(page, 'claude-code').getByRole('button', { name: '安装' }).click()
  const panel = row(page, 'claude-code').locator('.onboarding-panel')
  await expect(panel).toContainText('Anthropic 官方的安装脚本')
  await expect(panel.locator('.onboarding-cmd')).toContainText('curl -fsSL https://claude.ai/install.sh | bash')
  await page.screenshot({ path: info.outputPath('a-install-panel.png') })
  await panel.getByRole('button', { name: '开始安装' }).click()
  await expect(row(page, 'claude-code')).toContainText('正在安装…')
  await expect(row(page, 'claude-code').getByRole('button', { name: '取消' })).toBeVisible()
  // 同一时刻只有一个动作：另一行的安装被拒绝，原因就地显示。
  await row(page, 'codex').getByRole('button', { name: '安装' }).click()
  await row(page, 'codex').getByRole('button', { name: '开始安装' }).click()
  await expect(row(page, 'codex')).toContainText('another install or login is still running')
  // 装好：变成“已安装 · 未登录”，装了的排第一并推荐，面板等用户点登录，不自动发起。
  await expect(row(page, 'claude-code')).toContainText('已安装 · 未登录', { timeout: 10_000 })
  await expect(card(page).locator('.onboarding-row').nth(0)).toHaveAttribute('data-runtime', 'claude-code')
  await expect(panel).toContainText('装好了')
  expect(state.logs).toEqual(['claude-code:install'])
  await panel.getByRole('button', { name: '登录' }).click()
  await expect(row(page, 'claude-code')).toContainText('正在登录…')
  await expect(panel.getByRole('button', { name: '重新打开登录页' })).toBeEnabled({ timeout: 10_000 })
  // 要粘贴代码：行里多一个输入框，不让用户去终端。
  const code = panel.getByRole('textbox', { name: '登录代码' })
  await expect(code).toBeVisible({ timeout: 10_000 })
  await code.fill('abc')
  await panel.getByRole('button', { name: '确定' }).click()
  // 就绪：引导结束，后端记下用的运行时；卡片消失，回到普通的新任务页（欢迎语加三条示例）；输入框恢复；模型选择器选中这个运行时。
  await expect(card(page)).toHaveCount(0, { timeout: 10_000 })
  await expect.poll(() => state.onboarding.runtime).toBe('claude-code')
  await expect(page.locator('.welcome-sample')).toHaveCount(3)
  await expect(textbox).toHaveValue('草稿先放着')
  await expect(textbox).not.toHaveAttribute('placeholder', '接上运行时后就能发消息')
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).not.toContainText('还没有可用的运行时')
  await page.waitForTimeout(600)
  await page.screenshot({ path: info.outputPath('c-ready.png') })
  // 示例只填入不发送；没选工作目录（默认私有目录）时是不依赖已有文件的那套。
  await page.locator('.welcome-sample').first().click()
  await expect(textbox).toHaveValue('把我这周在飞书里的会议、文档和消息整理成一份周报：按项目分组，写清进展、风险和下周计划。')
  expect(state.created).toHaveLength(0)
  // 第一条消息照常建任务；重新打开会回到上次的任务，点“新建”还是普通的新任务页：示例常驻，没有卡片和提示。
  await page.getByRole('button', { name: '发送', exact: true }).click()
  await expect.poll(() => state.created.length).toBe(1)
  expect(state.created[0].runtime).toBe('claude-code')
  await page.goto('/')
  await page.getByRole('button', { name: '新建', exact: true }).click()
  await expect(page.locator('.welcome')).toBeVisible()
  await expect(page.locator('.welcome-sample')).toHaveCount(3)
  await expect(card(page)).toHaveCount(0)
  await expect(page.locator('.onboarding-notice')).toHaveCount(0)
  await expect(page.getByRole('textbox')).not.toHaveAttribute('placeholder', '接上运行时后就能发消息')
})

test('本机已装 Claude Code 但没登录：装了的排第一，一键登录在行里等浏览器', async ({ page }, info) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const state = newState({ needsCode: false })
  state.runtimes[0] = installed('claude-code', 'Claude Code', 'login_required')
  await mockBackend(page, state)
  await page.goto('/')
  const rows = card(page).locator('.onboarding-row')
  await expect(rows.nth(0)).toHaveAttribute('data-runtime', 'claude-code')
  await expect(rows.nth(0)).toContainText('本机 · 2.1.3')
  await expect(rows.nth(0).getByRole('button', { name: '登录' })).toHaveClass(/is-primary/)
  await expect(rows.nth(1)).toHaveAttribute('data-runtime', 'remote')
  await expect(rows.nth(1).getByRole('button', { name: '登录' })).not.toHaveClass(/is-primary/)
  // 工具条里的模型选择器和卡片同步。
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).toContainText('Claude Code · 未登录')
  await rows.nth(0).getByRole('button', { name: '登录' }).click()
  await expect(rows.nth(0)).toContainText('已安装 · 正在登录…')
  await expect(rows.nth(0).locator('.onboarding-panel')).toContainText('已在浏览器里打开 Anthropic 的登录页')
  await expect(rows.nth(0).getByRole('button', { name: '重新打开登录页' })).toBeEnabled({ timeout: 10_000 })
  await page.waitForTimeout(600)
  await page.screenshot({ path: info.outputPath('b-login.png') })
  // 不用粘贴代码的登录：完成后自动就绪，引导结束，回到带示例的新任务页。
  await expect(card(page)).toHaveCount(0, { timeout: 10_000 })
  await expect.poll(() => state.onboarding.runtime).toBe('claude-code')
  await expect(page.locator('.welcome-sample')).toHaveCount(3)
})

test('没有内置 Milo Cloud、本机也什么都没装：Claude Code 排第一并推荐，不显示 Milo Cloud', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const state = newState({ inference: { available: false, connected: false, has_token: false } })
  await mockBackend(page, state)
  await page.goto('/')
  const rows = card(page).locator('.onboarding-row')
  await expect(rows.nth(0)).toHaveAttribute('data-runtime', 'claude-code')
  await expect(rows.nth(0).getByRole('button', { name: '安装' })).toHaveClass(/is-primary/)
  await expect(rows.nth(1)).toHaveAttribute('data-runtime', 'codex')
  await expect(card(page).locator('[data-runtime="remote"]')).toHaveCount(0)
  // 更多运行时：Grok、DeepSeek 只有“怎么装”。
  await card(page).getByRole('button', { name: /更多运行时/ }).click()
  await expect(row(page, 'grok').getByRole('button', { name: '怎么装' })).toBeVisible()
  await row(page, 'grok').getByRole('button', { name: '怎么装' }).click()
  await expect(row(page, 'grok').locator('.onboarding-panel')).toContainText('命令名 grok')
})

test('内置了 Milo Cloud：点登录不用填地址，直接按服务给的方式登录，界面上看不到地址', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const state = newState()
  await mockBackend(page, state)
  await page.goto('/')
  const service = card(page).locator('[data-runtime="remote"]')
  await service.getByRole('button', { name: '登录' }).click()
  const panel = service.locator('.onboarding-panel')
  await expect(panel.getByRole('button', { name: '使用 Google 账号登录' })).toBeVisible()
  await expect(panel.getByRole('textbox', { name: '令牌' })).toBeVisible()
  await expect(panel.getByRole('textbox', { name: '服务地址' })).toHaveCount(0)
  await expect(panel).toContainText('充值')
  await expect(card(page)).not.toContainText('milo.example')
  if (process.env.SHOT) await page.screenshot({ path: process.env.SHOT })
})

test('没装成：说明退出码和最后一行，能看日志、重试；登录能取消', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const state = newState({ failInstall: true })
  await mockBackend(page, state)
  await page.goto('/')
  await row(page, 'claude-code').getByRole('button', { name: '安装' }).click()
  await row(page, 'claude-code').getByRole('button', { name: '开始安装' }).click()
  const claude = row(page, 'claude-code')
  await expect(claude).toContainText('没装成', { timeout: 10_000 })
  await expect(claude.locator('.onboarding-panel')).toContainText('退出码 1')
  await expect(claude.locator('.onboarding-panel')).toContainText('Could not resolve host')
  await claude.getByRole('button', { name: '看日志' }).click()
  await expect(claude.locator('.onboarding-log')).toContainText('[exit: exit status 1]')
  await expect(claude.getByRole('button', { name: '重试' })).toBeVisible()
  // 换到一台已装好的 Codex 登录，然后取消。
  state.runtimes[1] = installed('codex', 'Codex', 'login_required')
  delete state.runtimes[0].action
  await page.reload()
  await row(page, 'codex').getByRole('button', { name: '登录' }).click()
  await expect(row(page, 'codex')).toContainText('正在登录…')
  await row(page, 'codex').getByRole('button', { name: '取消' }).click()
  await expect(row(page, 'codex')).toContainText('已安装 · 未登录')
  expect(state.runtimes[1].action).toBeUndefined()
})

test('之后的启动：当前运行时失效只出一条提示；设置页里能重新检测和重新显示引导', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const state = newState({ onboarding: { completed_at: '2026-11-20T08:12:00Z', runtime: 'claude-code' } })
  state.runtimes[0] = installed('claude-code', 'Claude Code', 'login_required')
  await mockBackend(page, state)
  await page.addInitScript(() => { localStorage.setItem('milo.task.draft.runtime', 'claude-code') })
  await page.goto('/')
  await expect(card(page)).toHaveCount(0)
  const notice = page.locator('.onboarding-notice')
  await expect(notice).toContainText('Claude Code 登录已过期')
  await expect(notice.getByRole('button', { name: '重新登录' })).toBeVisible()
  await expect(page.getByRole('button', { name: '发送', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).toContainText('Claude Code · 未登录')
  // 模型菜单只列可用的运行时（用户 11-23）：不可用的 Claude Code 不出现在对话里，底部只有一个「管理运行时」。
  await page.getByRole('button', { name: '选择模型', exact: true }).click()
  const menu = page.locator('.model-catalog')
  await expect(menu).toContainText('还没有可用的运行时')
  await expect(menu.getByRole('button', { name: 'Claude Code（本机）' })).toHaveCount(0)
  await expect(menu.getByRole('button', { name: 'Claude Code · 登录' })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  // “换一个”打开输入框上的模型菜单，不在对话里展开整张就绪卡。
  await notice.getByRole('button', { name: '换一个' }).click()
  await expect(menu).toBeVisible()
  await expect(card(page)).toHaveCount(0)
  // “管理运行时”：打开设置并停在运行时卡片；同一份检测结果，底部重新检测、重新显示引导。
  await menu.getByRole('button', { name: '管理运行时' }).click()
  await expect(page.getByRole('heading', { name: '运行时' })).toBeInViewport()
  const settings = page.locator('.onboarding-settings')
  await expect(settings.locator('.onboarding-row')).toHaveCount(5)
  await expect(settings).toContainText('首次引导')
  await expect(settings).toContainText('已完成')
  await settings.getByRole('button', { name: '重新显示引导' }).click()
  await expect(settings).toContainText('还没完成')
  expect(state.onboarding).toEqual({})
})

test('窄屏不溢出', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await mockBackend(page, newState())
  await page.goto('/')
  await expect(card(page)).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
