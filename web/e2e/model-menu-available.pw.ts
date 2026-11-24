import { expect, test } from '@playwright/test'

// 模型菜单只列可用的运行时（用户 11-23：不可用的运行时出现在对话里会占用注意力）。
// 没装、没登录的本机运行时和登录过期的推理服务都不在菜单里，搜索也搜不到；底部一个「管理运行时」打开设置并停在运行时卡片。
const ready = (id: string, name: string) => ({ id, name, installed: true, available: true, task_capable: true, auth: 'signed_in', version: '1.0.0' })
const runtimes = [
  ready('claude-code', 'Claude Code'),
  ready('codex', 'Codex'),
  ready('deepseek', 'DeepSeek'),
  { id: 'grok', name: 'Grok', installed: false, available: false, task_capable: false, reason: 'not_installed', auth: 'unknown', install: 'manual' },
]
const catalog = (value: string, name: string) => ({ default_model: value, models: [{ value, display_name: name, connection: 'native' }] })

for (const width of [1440, 390]) test(`模型菜单只列可用的运行时，不可用的去设置里管 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => {
    localStorage.setItem('milo.locale', 'zh-CN')
    localStorage.setItem('milo.task.draft.runtime', 'claude-code')
  })
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/runtimes') return route.fulfill({ json: { runtimes } })
    if (path === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T08:12:00Z', runtime: 'claude-code' } })
    if (path === '/api/inference') return route.fulfill({ json: { url: 'http://127.0.0.1:8800', has_token: true } })
    // 推理服务登录过期：目录接口 401。
    if (path === '/api/inference/models') return route.fulfill({ status: 401, json: { error: '登录已过期，请重新登录推理服务' } })
    if (path === '/api/model-settings') return route.fulfill({ json: { runtimes: [] } })
    if (path === '/api/model-settings/claude-code/models') return route.fulfill({ json: catalog('default', 'Default (recommended)') })
    if (path === '/api/model-settings/codex/models') return route.fulfill({ json: catalog('gpt-5.6', 'GPT-5.6') })
    if (path === '/api/model-settings/deepseek/models') return route.fulfill({ json: catalog('deepseek-v4', 'DeepSeek V4') })
    if (path === '/api/model-settings/grok/models') return route.fulfill({ status: 500, json: { error: 'should not be requested' } })
    if (path === '/api/tasks') return route.fulfill({ json: [] })
    return route.fulfill({ json: {} })
  })
  const grokCatalog: string[] = []
  page.on('request', request => { if (new URL(request.url()).pathname === '/api/model-settings/grok/models') grokCatalog.push(request.url()) })
  await page.goto('/')

  await page.getByRole('button', { name: '选择模型', exact: true }).click()
  const menu = page.locator('.model-catalog')
  // 打开时停在当前运行时的模型列表；返回第一级只看到三个可用的本机运行时。
  await expect(menu.getByRole('button', { name: 'Default (recommended)', exact: true })).toBeVisible()
  await menu.getByRole('button', { name: '返回运行时列表' }).click()
  const rows = menu.locator('.model-runtime-row')
  await expect(rows).toHaveCount(3)
  await expect(menu.getByRole('button', { name: 'Claude Code（本机）' })).toBeVisible()
  await expect(menu.getByRole('button', { name: 'Codex（本机）' })).toBeVisible()
  await expect(menu.getByRole('button', { name: 'DeepSeek（本机）' })).toBeVisible()
  await expect(menu.getByRole('button', { name: 'Grok（本机）' })).toHaveCount(0)
  await expect(menu.getByRole('button', { name: 'Milo 推理服务', exact: true })).toHaveCount(0)
  // 菜单里不出现任何警告、登录或安装按钮。
  await expect(menu.locator('.model-row-warning, .model-row-action')).toHaveCount(0)
  await expect(menu).not.toContainText('登录已过期')
  await expect(menu).not.toContainText('PATH 里没有')
  await page.screenshot({ path: info.outputPath(`menu-${width}.png`) })

  // 搜索只搜可用的运行时：搜 grok 没有结果，也不读 Grok 的模型目录。
  await menu.getByRole('textbox', { name: '搜索模型' }).fill('grok')
  await expect(menu.getByText('没有匹配的模型')).toBeVisible()
  await menu.getByRole('textbox', { name: '搜索模型' }).fill('gpt')
  await expect(menu.getByRole('button', { name: 'GPT-5.6', exact: true })).toBeVisible()
  expect(grokCatalog).toEqual([])

  // 底部只有一个入口：管理运行时 → 设置 → 通用 → 运行时，这里列出全部，包括没装的和登录过期的。
  const footer = menu.locator('.model-catalog-footer button')
  await expect(footer).toHaveCount(1)
  await footer.click()
  await expect(menu).toHaveCount(0)
  const card = page.locator('#settings-runtimes')
  await expect(card.getByRole('heading', { name: '运行时' })).toBeInViewport()
  await expect(card).toContainText('Grok')
  await expect(card).toContainText('PATH 里没有 grok 命令，所以检测不到')
  await expect(card).toContainText('Milo 推理服务')
  await page.screenshot({ path: info.outputPath(`settings-${width}.png`) })
})
