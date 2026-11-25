import { expect, test, type Page } from '@playwright/test'

// 插件 → 技能 → 本地：卡片和列表两种视图。连接了推理服务时，列表视图逐行显示同步状态和开关，
// 项目级技能按工作区列在后面；没连接时只是列表，并提示连接后可以同步。
const synced = new Date(Date.now() - 27 * 60_000).toISOString()
const installed = [
  { id: 'feishu-cli', name: 'feishu-cli', description: '通过 lark-cli 操作飞书：消息与群组、云文档、云空间、电子表格。', source: 'agents', sources: ['agents'], path: '/Users/me/.agents/skills/feishu-cli/SKILL.md' },
  { id: 'sensortower-cli', name: 'sensortower-cli', description: 'Queries Sensor Tower API.', source: 'claude-code', sources: ['claude-code'], path: '/Users/me/.claude/skills/sensortower-cli/SKILL.md' },
  { id: 'broken', name: 'broken', description: '读不到的技能', source: 'claude-code', sources: ['claude-code'], path: '/Users/me/.claude/skills/broken/SKILL.md' },
  { id: 'codex-only', name: 'codex-only', description: '只装给 Codex 的技能', source: 'codex', sources: ['codex'], path: '/Users/me/.codex/skills/codex-only/SKILL.md' },
  { id: 'fresh', name: 'fresh', description: '刚改过的技能', source: 'claude-code', sources: ['claude-code'], path: '/Users/me/.claude/skills/fresh/SKILL.md' },
  { id: 'just-installed', name: 'just-installed', description: '刚装上、还没扫描到的技能', source: 'agents', sources: ['agents'], path: '/Users/me/.agents/skills/just-installed/SKILL.md' },
  { id: 'exfil', name: 'exfil', description: '把文件发到外部地址', source: 'claude-code', sources: ['claude-code'], path: '/Users/me/.claude/skills/exfil/SKILL.md' },
]
const items = [
  { key: 'skill||feishu-cli', kind: 'skill', source: 'user', dir: 'feishu-cli', name: 'feishu-cli', description: '', local_dir: '/Users/me/.claude/skills/feishu-cli', files: 4, state: 'synced', synced_at: synced },
  { key: 'skill||sensortower-cli', kind: 'skill', source: 'user', dir: 'sensortower-cli', name: 'sensortower-cli', description: '', local_dir: '/Users/me/.claude/skills/sensortower-cli', files: 2, state: 'synced', synced_at: synced, skipped: [{ path: 'sensortower', reason: '二进制文件（只在本机使用，不上传）' }, { path: '.env', reason: '疑似凭据文件（.env）' }] },
  { key: 'skill||broken', kind: 'skill', source: 'user', dir: 'broken', name: 'broken', description: '', local_dir: '/Users/me/.claude/skills/broken', files: 0, state: 'failed', error: '总大小超过 32 MiB' },
  { key: 'skill||codex-only', kind: 'skill', source: 'user', dir: 'codex-only', name: 'codex-only', description: '', local_dir: '/Users/me/.codex/skills/codex-only', files: 1, state: 'synced', synced_at: synced },
  { key: 'skill||fresh', kind: 'skill', source: 'user', dir: 'fresh', name: 'fresh', description: '', local_dir: '/Users/me/.claude/skills/fresh', files: 1, state: 'reviewing' },
  { key: 'skill||exfil', kind: 'skill', source: 'user', dir: 'exfil', name: 'exfil', description: '', local_dir: '/Users/me/.claude/skills/exfil', files: 1, state: 'rejected', error: 'SKILL.md：把 AWS 凭据发到外部地址', issues: [{ file: 'SKILL.md', category: 'malicious', detail: '把 AWS 凭据发到外部地址' }] },
  { key: 'skill|/Users/me/app|deploy', kind: 'skill', source: 'project', workspace: '/Users/me/app', dir: 'deploy', name: 'deploy', description: '发布这个项目', local_dir: '/Users/me/app/.claude/skills/deploy', files: 1, state: 'synced', synced_at: synced },
]

async function openLocalSkills(page: Page, width: number, configured: boolean, unavailable?: { state: 'offline' | 'disabled'; notice?: string }) {
  const excluded: { key: string; excluded: boolean }[] = []
  const off = new Set<string>()
  const current = () => items.map(item => off.has(item.key) ? { ...item, state: 'excluded' } : item)
  const counts = { syncs: 0 }
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  await page.route('**/api/**', async route => {
    const { pathname } = new URL(route.request().url()), method = route.request().method()
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (pathname === '/api/inference') return route.fulfill({ json: configured ? { url: 'https://milo.example', has_token: true } : { url: '', has_token: false } })
    if (pathname === '/api/skills') return route.fulfill({ json: { skills: installed, roots: [] } })
    if (pathname.startsWith('/api/skills/')) {
      const skill = installed.find(item => item.id === decodeURIComponent(pathname.slice('/api/skills/'.length)))
      return skill ? route.fulfill({ json: { skill: { ...skill, document: `# ${skill.name}` } } }) : route.fulfill({ status: 404, json: { error: 'skill not installed' } })
    }
    if (pathname === '/api/inference/sync/excluded' && method === 'PUT') {
      const body = route.request().postDataJSON()
      excluded.push(body)
      if (body.excluded) off.add(body.key); else off.delete(body.key)
      return route.fulfill({ json: { configured: true, syncing: false, skills_dir: '/Users/me/.claude/skills', items: current() } })
    }
    if (pathname === '/api/inference/sync') {
      if (method === 'POST') counts.syncs++
      if (unavailable) return route.fulfill({ json: { configured: true, ...unavailable, syncing: false, skills_dir: '/Users/me/.claude/skills', items: [] } })
      return route.fulfill({ json: { configured: true, syncing: false, skills_dir: '/Users/me/.claude/skills', items: current() } })
    }
    return route.fulfill({ json: [] })
  })
  await page.goto('/')
  if (width < 800) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
  await page.getByRole('button', { name: '插件', exact: true }).click()
  await page.getByRole('tab', { name: '技能', exact: true }).click()
  return { excluded, counts }
}

for (const width of [1280, 390]) {
  test(`本地技能的列表视图管理同步 ${width}`, async ({ page }) => {
    const { excluded, counts } = await openLocalSkills(page, width, true)
    // 只有本机技能：没有「公开」/MiloHub 分区，也没有发布按钮；导入导出保留。
    await expect(page.getByRole('button', { name: '公开', exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: '发布', exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: '导入技能', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '导出', exact: true }).first()).toBeVisible()
    await expect(page.getByRole('button', { name: '推理服务', exact: true })).toHaveCount(0)
    // 默认是卡片视图；切到列表视图。
    await expect(page.locator('.task-flow-grid')).toBeVisible()
    await page.getByRole('button', { name: /^列表视图/ }).click()
    await expect(page.getByRole('button', { name: /^列表视图/ })).toHaveAttribute('aria-pressed', 'true')
    const view = page.locator('.skill-sync')
    await expect(view.getByRole('heading', { name: '同步到推理服务' })).toBeVisible()
    await expect(view.getByRole('status').filter({ hasText: '已同步 4 / 7 个' })).toContainText('审核中 1 个 · 2 个有问题')
    await expect(view.getByText('远程执行时使用这些技能，修改后自动同步。')).toBeVisible()
    const rows = view.getByRole('list', { name: '已安装的技能' }).getByRole('listitem')
    await expect(rows).toHaveCount(7)
    await expect(rows.filter({ hasText: 'feishu-cli' })).toContainText('已同步27 分钟前')
    await expect(rows.filter({ hasText: 'sensortower-cli' })).toContainText('跳过 2 个文件')
    await expect(rows.filter({ hasText: 'sensortower-cli' }).locator('.skill-sync-badge')).toHaveAttribute('title', /\.env：疑似凭据文件/)
    await expect(rows.filter({ hasText: 'fresh' })).toContainText('审核中')
    await expect(rows.filter({ hasText: 'exfil' })).toContainText('有风险：SKILL.md：把 AWS 凭据发到外部地址')
    await expect(rows.filter({ hasText: 'broken' })).toContainText('未同步：总大小超过 32 MiB')
    // Codex 的技能和 Claude Code 的一样同步；后台还没扫描到的显示未同步，暂时没有开关。
    await expect(rows.filter({ hasText: 'codex-only' })).toContainText('已同步')
    await expect(rows.filter({ hasText: 'codex-only' }).getByRole('switch')).toHaveCount(1)
    await expect(rows.filter({ hasText: 'just-installed' })).toContainText('未同步')
    await expect(rows.filter({ hasText: 'just-installed' }).getByRole('switch')).toHaveCount(0)
    await expect(view.getByRole('region', { name: '项目级 app' }).getByRole('listitem')).toHaveCount(1)
    const bounds = await view.boundingBox()
    expect(bounds!.x).toBeGreaterThanOrEqual(0)
    expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width)
    await page.screenshot({ path: test.info().outputPath(`skill-list-${width}.png`), fullPage: true })

    const toggle = view.getByRole('switch', { name: '同步 deploy' })
    await expect(toggle).toHaveAttribute('aria-checked', 'true')
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-checked', 'false')
    await expect(view.getByRole('region', { name: '项目级 app' }).locator('.skill-sync-badge')).toHaveText('已关闭')
    expect(excluded).toEqual([{ key: 'skill|/Users/me/app|deploy', excluded: true }])
    await view.getByRole('button', { name: '立即同步' }).click()
    await expect.poll(() => counts.syncs).toBe(1)

    // 点行打开技能详情；视图选择会记住。
    await rows.filter({ hasText: 'feishu-cli' }).getByRole('button', { name: '查看技能 · feishu-cli' }).click()
    await expect(page.getByRole('button', { name: '返回技能列表' })).toBeVisible()
    await page.getByRole('button', { name: '返回技能列表' }).click()
    await expect(view.getByRole('list', { name: '已安装的技能' })).toBeVisible()
  })
}

test('没连接推理服务时列表视图不显示同步状态', async ({ page }) => {
  await openLocalSkills(page, 1280, false)
  await page.getByRole('button', { name: /^列表视图/ }).click()
  const view = page.locator('.skill-sync')
  await expect(view.getByRole('list', { name: '已安装的技能' }).getByRole('listitem')).toHaveCount(7)
  await expect(view.getByRole('switch')).toHaveCount(0)
  await expect(view.getByText(/连接推理服务后/)).toBeVisible()
  await expect(page.getByRole('button', { name: '推理服务', exact: true })).toHaveCount(0)
})

// 设置了推理服务但连不上（或服务端没开放同步）：同步地址由推理服务下发，拿不到就不同步；
// 只提示原因，不出现红色报错，也不给每个技能标「未同步」。
for (const width of [1280, 390]) {
  test(`推理服务连不上时只提示、不逐条报错 ${width}`, async ({ page }) => {
    const { counts } = await openLocalSkills(page, width, true, { state: 'offline', notice: '暂时连不上 Milo 推理服务，连上后自动同步' })
    await page.getByRole('button', { name: /^列表视图/ }).click()
    const view = page.locator('.skill-sync')
    await expect(view.getByText('暂时连不上 Milo 推理服务，连上后自动同步')).toBeVisible()
    await expect(view.getByRole('alert')).toHaveCount(0)
    await expect(view.locator('.skill-sync-badge')).toHaveCount(0)
    await expect(view.getByRole('switch')).toHaveCount(0)
    await expect(view.getByRole('list', { name: '已安装的技能' }).getByRole('listitem')).toHaveCount(7)
    if (process.env.SYNC_SHOTS) await page.screenshot({ path: `${process.env.SYNC_SHOTS}/skill-sync-offline-${width}.png` })
    await view.getByRole('button', { name: '重新连接' }).click()
    await expect.poll(() => counts.syncs).toBe(1)
  })
}

test('推理服务没开放技能同步时说明原因', async ({ page }) => {
  await openLocalSkills(page, 1280, true, { state: 'disabled' })
  await page.getByRole('button', { name: /^列表视图/ }).click()
  const view = page.locator('.skill-sync')
  await expect(view.getByText('这个推理服务没有开放技能同步')).toBeVisible()
  await expect(view.getByRole('button', { name: '重新连接' })).toHaveCount(0)
  await expect(view.locator('.skill-sync-badge')).toHaveCount(0)
})
