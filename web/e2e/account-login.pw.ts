import { expect, test, type Page } from '@playwright/test'

// 内置了团队服务的版本：没登录只显示登录页。第一次用 Google 账号注册，之后用 Google 账号登录；
// 浏览器里在当前标签页往返，桌面端在系统浏览器里登录。登录后左下角和设置里显示头像。
type Account = { required: boolean; signed_in: boolean; account?: string; name?: string; picture?: string; server?: string; notice?: string; desktop?: boolean }
const server = 'https://milo.example.com'
const alice: Account = { required: true, signed_in: true, account: 'alice@example.com', name: 'Alice Zhang', picture: 'https://lh3.googleusercontent.com/a/alice', server }
// 1×1 的 PNG，代替 Google 的头像。
const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z/C/HgAGgwJ/lK3Q6wAAAABJRU5ErkJggg==', 'base64')

async function mockServer(page: Page, state: { account: Account; starts: unknown[]; polls: number; logouts: number }) {
  await page.route('https://lh3.googleusercontent.com/**', route => route.fulfill({ contentType: 'image/png', body: pixel }))
  // 浏览器里点登录后整页跳到团队服务，完成后回到 Milo：这里直接把它带回首页。
  const home = new URL('/', test.info().project.use.baseURL).href
  await page.route(`${server}/**`, route => { state.account = alice; return route.fulfill({ status: 302, headers: { Location: home } }) })
  await page.route('**/api/**', async route => {
    const { pathname } = new URL(route.request().url()), method = route.request().method()
    if (pathname === '/api/account') return route.fulfill({ json: state.account })
    if (pathname === '/api/account/login' && method === 'POST') { state.starts.push(route.request().postDataJSON()); return route.fulfill({ json: { id: 'login-1', login_url: `${server}/auth/google/start?login=abc` } }) }
    if (pathname === '/api/account/login/login-1') {
      if (++state.polls < 2) return route.fulfill({ json: { status: 'pending', error: '', account: '' } })
      state.account = { ...alice, desktop: true }
      return route.fulfill({ json: { status: 'done', error: '', account: 'alice@example.com' } })
    }
    if (pathname === '/api/account/logout' && method === 'POST') {
      state.logouts++
      state.account = { required: true, signed_in: false, server }
      return route.fulfill({ json: state.account })
    }
    if (!state.account.signed_in) return route.fulfill({ status: 401, json: { error: '请先登录 Milo', login_required: true } })
    if (pathname === '/api/inference') return route.fulfill({ json: { url: server, has_token: true, account: 'alice@example.com', managed: true } })
    if (pathname === '/api/inference/models') return route.fulfill({ json: { configured: true, url: server, account: 'alice@example.com', managed: true, default_model: 'service:astra', models: [{ value: 'service:astra', id: 'astra', display_name: 'GPT-6 Astra' }] } })
    if (pathname === '/api/runtimes' || pathname === '/api/model-settings') return route.fulfill({ json: { runtimes: [] } })
    return route.fulfill({ json: [] })
  })
}

for (const width of [1280, 390]) {
  test(`注册后进入应用，显示头像 ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
    const state = { account: { required: true, signed_in: false, server } as Account, starts: [] as unknown[], polls: 0, logouts: 0 }
    await mockServer(page, state)
    await page.goto('/')
    await expect(page.getByRole('heading', { name: '登录 Milo' })).toBeVisible()
    await expect(page.getByRole('button', { name: '使用 Google 账号登录' })).toBeVisible()
    await expect(page.getByText('团队服务 · milo.example.com')).toBeVisible()
    await expect(page.getByRole('button', { name: '设置', exact: true })).toHaveCount(0)
    const card = await page.locator('.account-login section').boundingBox()
    expect(card!.x + card!.width).toBeLessThanOrEqual(width)

    // 注册：当前标签页跳到 Google，完成后回到 Milo，已经登录。
    await page.getByRole('button', { name: '使用 Google 账号注册' }).click()
    await expect(page.getByRole('heading', { name: '你想完成什么？' })).toBeVisible({ timeout: 10_000 })
    expect(state.starts).toEqual([{ register: true, redirect: true }])

    if (width < 600) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
    const entry = page.getByRole('button', { name: 'Alice Zhang · 设置' })
    await expect(entry.locator('img.account-avatar')).toHaveAttribute('src', alice.picture!)
    await expect(entry.locator('img.account-avatar')).toHaveJSProperty('naturalWidth', 1)
    await expect(entry).toContainText('Alice Zhang')
    await entry.click()
    await expect(page.getByText('alice@example.com', { exact: true })).toBeVisible()
    await expect(page.locator('.account-settings-identity img.account-avatar')).toBeVisible()
    await expect(page.getByText('已连接 · alice@example.com · 1 个模型')).toBeVisible()
    await expect(page.getByRole('button', { name: '修改', exact: true })).toHaveCount(0)

    await page.getByRole('button', { name: '退出登录' }).click()
    await expect(page.getByRole('heading', { name: '登录 Milo' })).toBeVisible()
    expect(state.logouts).toBe(1)
  })
}

test('桌面端在系统浏览器里登录，完成后进入应用', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('milo.locale', 'zh-CN')
    const opened: string[] = []
    Object.assign(window, { openedURLs: opened })
    window.open = ((url: string) => { opened.push(url); return null }) as typeof window.open
  })
  const state = { account: { required: true, signed_in: false, server, desktop: true } as Account, starts: [] as unknown[], polls: 0, logouts: 0 }
  await mockServer(page, state)
  await page.goto('/')
  await page.getByRole('button', { name: '使用 Google 账号登录' }).click()
  await expect(page.getByRole('status')).toContainText('已在浏览器中打开 Google 登录页面')
  await expect(page.getByRole('link', { name: '没有打开？打开登录页面' })).toHaveAttribute('href', `${server}/auth/google/start?login=abc`)
  expect(state.starts).toEqual([{ register: false, redirect: false }])
  expect(await page.evaluate(() => (window as unknown as { openedURLs: string[] }).openedURLs)).toEqual([`${server}/auth/google/start?login=abc`])
  await expect(page.getByRole('heading', { name: '你想完成什么？' })).toBeVisible({ timeout: 10_000 })
})

test('没有头像时显示首字母；登录失败或失效时在登录页说明原因', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  const state = { account: { ...alice, picture: undefined } as Account, starts: [] as unknown[], polls: 0, logouts: 0 }
  await mockServer(page, state)
  await page.goto('/')
  await expect(page.getByRole('button', { name: 'Alice Zhang · 设置' }).locator('.account-avatar-initial')).toHaveText('A')
  state.account = { required: true, signed_in: false, server, notice: '登录没有完成：Google 账号 bob@gmail.com 还没有注册 Milo，请先点「注册」' }
  // 切回窗口时重新核对登录状态。
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
  await expect(page.getByRole('heading', { name: '登录 Milo' })).toBeVisible()
  await expect(page.getByRole('status')).toContainText('还没有注册 Milo')
})
