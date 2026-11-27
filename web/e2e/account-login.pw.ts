import { expect, test, type Page } from '@playwright/test'

// 不登录也能使用 Milo；连接推理服务时才认证，用 Google 还是令牌由推理服务决定（/api/inference/auth）。
// 浏览器里在当前标签页往返 Google，桌面端在系统浏览器里登录。用 Google 登录后左下角和设置里显示头像。
type Account = { signed_in: boolean; account?: string; name?: string; picture?: string; provider?: 'wechat'; server?: string; notice?: string; desktop?: boolean }
type Methods = { google: boolean; wechat?: boolean; token: boolean }
const server = 'https://milo.example.com'
const alice: Account = { signed_in: true, account: 'alice@example.com', name: 'Alice Zhang', picture: 'https://lh3.googleusercontent.com/a/alice', server }
// 1×1 的 PNG，代替 Google 的头像。
const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z/C/HgAGgwJ/lK3Q6wAAAABJRU5ErkJggg==', 'base64')
const models = [{ value: 'service:astra', id: 'astra', display_name: 'GPT-6 Astra' }]

type State = { account: Account; methods: Methods; starts: unknown[]; puts: unknown[]; polls: number; logouts: number; connected: boolean }
const newState = (account: Account, methods: Methods): State => ({ account, methods, starts: [], puts: [], polls: 0, logouts: 0, connected: account.signed_in })

// 后端给界面的账号：Google 是邮箱，微信是昵称（见 server/inference.go 的 accountLabel）。
const label = (account: Account) => account.provider === 'wechat' ? account.name : account.account

async function mockServer(page: Page, state: State) {
  await page.route('https://lh3.googleusercontent.com/**', route => route.fulfill({ contentType: 'image/png', body: pixel }))
  // 浏览器里点登录后整页跳到推理服务，完成后回到 Milo：这里直接把它带回首页。
  const home = new URL('/', test.info().project.use.baseURL).href
  await page.route(`${server}/**`, route => { state.account = alice; state.connected = true; return route.fulfill({ status: 302, headers: { Location: home } }) })
  await page.route('**/api/**', async route => {
    const { pathname, searchParams } = new URL(route.request().url()), method = route.request().method()
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (pathname === '/api/account') return route.fulfill({ json: state.account })
    if (pathname === '/api/account/login' && method === 'POST') { state.starts.push(route.request().postDataJSON()); return route.fulfill({ json: { id: 'login-1', login_url: `${server}/auth/google/start?login=abc` } }) }
    if (pathname === '/api/account/login/login-1') {
      if (++state.polls < 2) return route.fulfill({ json: { status: 'pending', error: '', account: '' } })
      state.account = { ...alice, desktop: true }
      state.connected = true
      return route.fulfill({ json: { status: 'done', error: '', account: 'alice@example.com' } })
    }
    if (pathname === '/api/account/logout' && method === 'POST') {
      state.logouts++
      state.account = { signed_in: false, server, desktop: state.account.desktop }
      state.connected = false
      return route.fulfill({ json: state.account })
    }
    if (pathname === '/api/inference/auth') {
      return route.fulfill({ json: state.methods })
    }
    if (pathname === '/api/inference' && method === 'PUT') { state.puts.push(route.request().postDataJSON()); state.connected = true; return route.fulfill({ json: { available: true, connected: true, has_token: true } }) }
    if (pathname === '/api/inference') return route.fulfill({ json: state.connected ? { available: true, connected: true, has_token: true, account: label(state.account) } : { available: true, connected: false, has_token: false } })
    if (pathname === '/api/inference/models') return route.fulfill({ json: state.connected ? { configured: true, account: label(state.account), default_model: 'service:astra', models } : { configured: false, models: [] } })
    if (pathname === '/api/runtimes' || pathname === '/api/model-settings') return route.fulfill({ json: { runtimes: [] } })
    return route.fulfill({ json: [] })
  })
}

async function openInferenceDialog(page: Page, width: number) {
  if (width < 600) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
  await page.getByRole('button', { name: '设置', exact: true }).click()
  await expect(page.getByText('未连接', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '连接', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '连接 Milo Cloud' })).toBeVisible()
}

for (const width of [1280, 390]) {
  test(`不登录直接进入应用，连接 Milo Cloud 时用 Google 注册 ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
    const state = newState({ signed_in: false, server }, { google: true, token: false })
    await mockServer(page, state)
    await page.goto('/')
    await expect(page.getByRole('heading', { name: '你想完成什么？' })).toBeVisible()

    await openInferenceDialog(page, width)
    const dialog = page.getByRole('dialog', { name: '连接 Milo Cloud' })
    // 地址是内置的，不显示也不让填；服务只开了 Google 登录，所以没有令牌输入框。
    await expect(dialog.getByLabel('服务地址')).toHaveCount(0)
    await expect(dialog).not.toContainText(new URL(server).host)
    await expect(dialog.getByRole('button', { name: '使用 Google 账号登录' })).toBeVisible()
    await expect(dialog.getByLabel('令牌')).toHaveCount(0)
    await expect(dialog.getByRole('button', { name: '保存并连接' })).toHaveCount(0)
    const box = await dialog.locator('.account-google').boundingBox()
    expect(box!.x + box!.width).toBeLessThanOrEqual(width)

    // 没有单独的注册：第一次用 Google 登录就自动建账号；当前标签页跳到 Google，完成后回到 Milo，已经连上 Milo Cloud。
    await expect(dialog.getByRole('button', { name: '使用 Google 账号注册' })).toHaveCount(0)
    await expect(dialog).toContainText('第一次登录会自动创建 Milo Cloud 账号')
    await expect(dialog.getByRole('button', { name: '使用微信登录' })).toHaveCount(0)
    await dialog.getByRole('button', { name: '使用 Google 账号登录' }).click()
    await expect(page.getByRole('heading', { name: '你想完成什么？' })).toBeVisible({ timeout: 10_000 })
    expect(state.starts).toEqual([{ register: false, redirect: true, provider: 'google' }])

    const entry = page.getByRole('button', { name: 'Alice Zhang · 设置' })
    // 窄屏上导航可能还收着（展开状态会记住）。
    if (width < 600 && !await page.locator('#task-list-panel.is-open').count()) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
    await expect(entry.locator('img.account-avatar')).toHaveAttribute('src', alice.picture!)
    await expect(entry.locator('img.account-avatar')).toHaveJSProperty('naturalWidth', 1)
    await entry.click()
    await expect(page.getByText('alice@example.com', { exact: true })).toBeVisible()
    await expect(page.locator('.account-settings-identity img.account-avatar')).toBeVisible()
    await expect(page.getByText('已连接 · alice@example.com · 1 个模型')).toBeVisible()
    await expect(page.getByRole('button', { name: '修改', exact: true })).toBeVisible()

    // 退出登录只断开推理服务，应用照常可用。
    await page.getByRole('button', { name: '退出登录' }).click()
    await expect(page.getByRole('button', { name: '退出登录' })).toHaveCount(0)
    expect(state.logouts).toBe(1)
    await expect(page.getByText('未连接', { exact: true })).toBeVisible()
  })
}

test('桌面端在系统浏览器里登录，完成后连上 Milo Cloud', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('milo.locale', 'zh-CN')
    const opened: string[] = []
    Object.assign(window, { openedURLs: opened })
    window.open = ((url: string) => { opened.push(url); return null }) as typeof window.open
  })
  const state = newState({ signed_in: false, server, desktop: true }, { google: true, token: true })
  await mockServer(page, state)
  await page.goto('/')
  await openInferenceDialog(page, 1280)
  const dialog = page.getByRole('dialog', { name: '连接 Milo Cloud' })
  // 服务两种方式都开着：Google 登录和令牌输入框都在。
  await expect(dialog.getByLabel('令牌')).toBeVisible()
  await dialog.getByRole('button', { name: '使用 Google 账号登录' }).click()
  await expect(dialog.getByRole('status')).toContainText('已在浏览器中打开 Google 登录页面')
  await expect(dialog.getByRole('link', { name: '没有打开？打开登录页面' })).toHaveAttribute('href', `${server}/auth/google/start?login=abc`)
  expect(state.starts).toEqual([{ register: false, redirect: false, provider: 'google' }])
  expect(await page.evaluate(() => (window as unknown as { openedURLs: string[] }).openedURLs)).toEqual([`${server}/auth/google/start?login=abc`])
  await expect(dialog).toHaveCount(0, { timeout: 10_000 })
  await expect(page.getByText('已连接 · alice@example.com · 1 个模型')).toBeVisible()
  // 设置最上面出现账号。
  await expect(page.getByRole('button', { name: '退出登录' })).toBeVisible()
})

test('服务只接受令牌时只显示令牌输入框', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  const state = newState({ signed_in: false, server }, { google: false, token: true })
  await mockServer(page, state)
  await page.goto('/')
  await openInferenceDialog(page, 1280)
  const dialog = page.getByRole('dialog', { name: '连接 Milo Cloud' })
  await expect(dialog.getByLabel('令牌')).toBeVisible()
  await expect(dialog.getByRole('button', { name: '使用 Google 账号登录' })).toHaveCount(0)
  await dialog.getByLabel('令牌').fill('milo-admin')
  await dialog.getByRole('button', { name: '保存并连接' }).click()
  await expect(dialog).toHaveCount(0)
  expect(state.puts).toEqual([{ token: 'milo-admin' }])
  await expect(page.getByText(/^已连接 · 1 个模型$/)).toBeVisible()
  // 填写令牌连接不是 Google 登录：没有账号区。
  await expect(page.getByRole('button', { name: '退出登录' })).toHaveCount(0)
})

test('没有头像时显示首字母；令牌被服务端拒绝时连接框里说明原因', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  const state = newState({ ...alice, picture: undefined }, { google: true, token: false })
  await mockServer(page, state)
  await page.goto('/')
  await expect(page.getByRole('button', { name: 'Alice Zhang · 设置' }).locator('.account-avatar-initial')).toHaveText('A')
  state.account = { signed_in: false, server, notice: '登录已过期或账号已被停用，请重新登录' }
  state.connected = false
  // 切回窗口时重新核对登录状态：应用照常可用，只是推理服务断开了。
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
  await expect(page.getByRole('button', { name: 'Alice Zhang · 设置' })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: '你想完成什么？' })).toBeVisible()
  await openInferenceDialog(page, 1280)
  await expect(page.getByRole('dialog').getByRole('status')).toContainText('登录已过期')
})

// 服务开了微信登录：连接弹窗里 Google 下面多一个「使用微信登录」，桌面端在系统浏览器里打开扫码页；
// 微信账号没有邮箱，左下角和设置里显示微信昵称和头像。
test('服务开了微信登录时可以用微信扫码登录', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.addInitScript(() => {
    localStorage.setItem('milo.locale', 'zh-CN')
    const opened: string[] = []
    Object.assign(window, { openedURLs: opened })
    window.open = ((url: string) => { opened.push(url); return null }) as typeof window.open
  })
  const wang: Account = { signed_in: true, account: 'wechat-0123456789ab', name: '老王', picture: 'https://thirdwx.qlogo.cn/mmopen/wang/132', provider: 'wechat', server, desktop: true }
  const state = newState({ signed_in: false, server, desktop: true }, { google: true, wechat: true, token: false })
  await mockServer(page, state)
  await page.route('https://thirdwx.qlogo.cn/**', route => route.fulfill({ contentType: 'image/png', body: pixel }))
  await page.route('**/api/account/login', route => { state.starts.push(route.request().postDataJSON()); return route.fulfill({ json: { id: 'wx-1', login_url: `${server}/auth/wechat/start?login=abc` } }) })
  await page.route('**/api/account/login/wx-1', route => {
    if (++state.polls < 2) return route.fulfill({ json: { status: 'pending', error: '', account: '' } })
    state.account = wang
    state.connected = true
    return route.fulfill({ json: { status: 'done', error: '', account: wang.account } })
  })
  await page.goto('/')
  await openInferenceDialog(page, 1280)
  const dialog = page.getByRole('dialog', { name: '连接 Milo Cloud' })
  await expect(dialog.getByRole('button', { name: '使用 Google 账号登录' })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '使用微信登录' })).toBeVisible()
  await expect(dialog).toContainText('第一次登录会自动创建 Milo Cloud 账号')
  await page.waitForTimeout(500)
  await dialog.screenshot({ path: test.info().outputPath('wechat-connect-dialog.png') })
  await dialog.getByRole('button', { name: '使用微信登录' }).click()
  await expect(dialog.getByRole('status')).toContainText('已在浏览器中打开微信扫码页面')
  expect(state.starts).toEqual([{ register: false, redirect: false, provider: 'wechat' }])
  expect(await page.evaluate(() => (window as unknown as { openedURLs: string[] }).openedURLs)).toEqual([`${server}/auth/wechat/start?login=abc`])
  await expect(dialog).toHaveCount(0, { timeout: 10_000 })
  await expect(page.getByText('已连接 · 老王 · 1 个模型')).toBeVisible()
  const identity = page.locator('.account-settings-identity')
  await expect(identity).toContainText('老王')
  await expect(identity).toContainText('微信登录')
  await expect(identity).not.toContainText('wechat-0123456789ab')
  await expect(identity.locator('img.account-avatar')).toHaveAttribute('src', wang.picture!)
  await identity.scrollIntoViewIfNeeded()
  await page.screenshot({ path: test.info().outputPath('wechat-signed-in.png') })
})
