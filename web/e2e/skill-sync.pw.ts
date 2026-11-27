import { expect, test, type Page } from '@playwright/test'

// 插件 → 技能：只有卡片一种视图。连上 Milo Cloud 时，卡片底部右边是同步状态和开关，项目级技能按工作区单独成组；
// 没连接时卡片底部只有导出、删除，顶部状态条提示连接后可以同步。技能默认不同步，第一次同步前先弹隐私说明。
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
  { key: 'skill||codex-only', kind: 'skill', source: 'user', dir: 'codex-only', name: 'codex-only', description: '', local_dir: '/Users/me/.codex/skills/codex-only', files: 1, state: 'outdated', synced_at: synced },
  { key: 'skill||fresh', kind: 'skill', source: 'user', dir: 'fresh', name: 'fresh', description: '', local_dir: '/Users/me/.claude/skills/fresh', files: 1, state: 'reviewing' },
  { key: 'skill||exfil', kind: 'skill', source: 'user', dir: 'exfil', name: 'exfil', description: '', local_dir: '/Users/me/.claude/skills/exfil', files: 1, state: 'rejected', error: 'SKILL.md：把 AWS 凭据发到外部地址', issues: [{ file: 'SKILL.md', category: 'malicious', detail: '把 AWS 凭据发到外部地址' }] },
  { key: 'skill|/Users/me/app|deploy', kind: 'skill', source: 'project', workspace: '/Users/me/app', dir: 'deploy', name: 'deploy', description: '发布这个项目', local_dir: '/Users/me/app/.claude/skills/deploy', files: 1, state: 'synced', synced_at: synced },
]

async function openLocalSkills(page: Page, width: number, configured: boolean, unavailable?: { state: 'offline' | 'disabled'; notice?: string }, fresh = false) {
  // fresh：刚连上、从没同步过的用户，所有技能默认关闭，也没同意过隐私说明。
  const included: { key: string; included: boolean }[] = []
  const off = new Set<string>(fresh ? items.map(item => item.key) : [])
  const current = () => items.map(item => off.has(item.key) ? { ...item, state: 'excluded', synced_at: undefined } : fresh ? { ...item, state: 'synced', synced_at: synced } : item)
  const counts = { syncs: 0, privacy: 0 }
  let accepted = !fresh
  const status = () => ({ configured: true, syncing: false, privacy_accepted: accepted, skills_dir: '/Users/me/.claude/skills', items: current() })
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => localStorage.setItem('milo.locale', 'zh-CN'))
  await page.route('**/api/**', async route => {
    const { pathname } = new URL(route.request().url()), method = route.request().method()
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (pathname === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (pathname === '/api/inference') return route.fulfill({ json: configured ? { available: true, connected: true, has_token: true } : { available: true, connected: false, has_token: false } })
    if (pathname === '/api/skills') return route.fulfill({ json: { skills: installed, roots: [] } })
    if (pathname.startsWith('/api/skills/')) {
      const skill = installed.find(item => item.id === decodeURIComponent(pathname.slice('/api/skills/'.length)))
      return skill ? route.fulfill({ json: { skill: { ...skill, document: `# ${skill.name}` } } }) : route.fulfill({ status: 404, json: { error: 'skill not installed' } })
    }
    if (pathname === '/api/inference/sync/included' && method === 'PUT') {
      const body = route.request().postDataJSON()
      if (body.included && !accepted) return route.fulfill({ status: 428, json: { error: '第一次同步前请先阅读并同意技能同步的隐私说明' } })
      included.push(body)
      if (body.included) off.delete(body.key); else off.add(body.key)
      return route.fulfill({ json: status() })
    }
    if (pathname === '/api/inference/sync/privacy' && method === 'POST') {
      counts.privacy++
      accepted = true
      return route.fulfill({ json: status() })
    }
    if (pathname === '/api/inference/sync') {
      if (method === 'POST') counts.syncs++
      if (unavailable) return route.fulfill({ json: { configured: true, ...unavailable, syncing: false, skills_dir: '/Users/me/.claude/skills', items: [] } })
      return route.fulfill({ json: status() })
    }
    return route.fulfill({ json: [] })
  })
  await page.goto('/')
  if (width < 800) await page.getByRole('button', { name: '展开或收起导航', exact: true }).click()
  await page.getByRole('button', { name: '插件', exact: true }).click()
  await page.getByRole('tab', { name: '技能', exact: true }).click()
  return { included, counts }
}

for (const width of [1280, 390]) {
  test(`技能卡片底部管理同步 ${width}`, async ({ page }) => {
    const { included, counts } = await openLocalSkills(page, width, true)
    await expect(page.getByRole('button', { name: '导入技能', exact: true })).toBeVisible()
    // 没有卡片 / 列表切换。
    await expect(page.getByRole('button', { name: /列表视图|卡片视图/ })).toHaveCount(0)
    const strip = page.locator('.skill-strip')
    await expect(strip).toHaveCount(1)
    await expect(strip.getByRole('status')).toContainText('已选 7 / 7 · 已同步 3')
    await expect(strip.getByRole('status')).toContainText('1 个有更新')
    await expect(strip.getByRole('status')).toContainText('审核中 1')
    await expect(strip.getByRole('status')).toContainText('2 个有问题')
    await expect(strip).toContainText('只有部分运行时能用')
    const cards = page.locator('.task-flow-grid').first().locator('article')
    await expect(cards).toHaveCount(7)
    const card = (name: string) => cards.filter({ has: page.getByRole('heading', { name, exact: true }) })
    await expect(card('feishu-cli')).toContainText('已同步')
    await expect(card('feishu-cli').getByRole('button', { name: '导出' })).toBeVisible()
    await expect(card('sensortower-cli').locator('.skill-sync-badge')).toHaveClass(/warning/)
    await expect(card('sensortower-cli').locator('.skill-sync-badge')).toHaveAttribute('title', /\.env：疑似凭据文件/)
    await expect(card('fresh')).toContainText('审核中')
    await expect(card('exfil')).toContainText('有风险')
    await expect(card('exfil').locator('.skill-sync-badge')).toHaveAttribute('title', /把 AWS 凭据发到外部地址/)
    await expect(card('broken')).toContainText('同步失败')
    await expect(card('codex-only').getByRole('switch')).toHaveCount(1)
    await expect(card('codex-only')).toContainText('有更新')
    await expect(card('just-installed')).toContainText('未同步')
    await expect(card('just-installed').getByRole('switch')).toHaveCount(0)
    const project = page.getByRole('region', { name: '项目级 app' })
    await expect(project.locator('article')).toHaveCount(1)
    for (const box of [await page.locator('.task-skill-library').boundingBox()]) {
      expect(box!.x).toBeGreaterThanOrEqual(0)
      expect(box!.x + box!.width).toBeLessThanOrEqual(width)
    }
    await page.screenshot({ path: test.info().outputPath(`skill-cards-${width}.png`), fullPage: true })
    if (process.env.SYNC_SHOTS) { await page.waitForTimeout(800); await page.screenshot({ path: `${process.env.SYNC_SHOTS}/skill-cards-synced-${width}.png`, fullPage: true }) }

    const toggle = project.getByRole('switch', { name: '同步 deploy' })
    await expect(toggle).toHaveAttribute('aria-checked', 'true')
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-checked', 'false')
    await expect(project.locator('.skill-sync-badge')).toHaveText('未同步')
    expect(included).toEqual([{ key: 'skill|/Users/me/app|deploy', included: false }])
    // 已同意过隐私说明：同步更新不再弹窗。
    await strip.getByRole('button', { name: '同步更新（1）' }).click()
    await expect.poll(() => counts.syncs).toBe(1)
    await expect(page.getByRole('dialog')).toHaveCount(0)

    // 点卡片打开技能详情，返回后还是卡片。
    await card('feishu-cli').getByRole('button', { name: '查看技能 · feishu-cli' }).click()
    await page.getByRole('button', { name: '返回技能列表' }).click()
    await expect(cards).toHaveCount(7)
  })
}

test('没连接 Milo Cloud 时卡片没有同步开关', async ({ page }) => {
  await openLocalSkills(page, 1280, false)
  const cards = page.locator('.task-flow-grid').first().locator('article')
  await expect(cards).toHaveCount(7)
  await expect(page.getByRole('switch')).toHaveCount(0)
  await expect(page.locator('.skill-sync-badge')).toHaveCount(0)
  const strip = page.locator('.skill-strip')
  await expect(strip).toContainText('连接 Milo Cloud 后')
  await expect(strip.getByRole('button', { name: '连接', exact: true })).toBeVisible()
  if (process.env.SYNC_SHOTS) { await page.waitForTimeout(800); await page.screenshot({ path: `${process.env.SYNC_SHOTS}/skill-cards-local-1280.png`, fullPage: true }) }
})

// 连上了但连不上服务（或服务端没开放同步）：状态条只提示原因，不出现红色报错，也不给每个技能标「未同步」。
for (const width of [1280, 390]) {
  test(`Milo Cloud 连不上时只提示、不逐条报错 ${width}`, async ({ page }) => {
    const { counts } = await openLocalSkills(page, width, true, { state: 'offline', notice: '暂时连不上 Milo Cloud，连上后自动同步' })
    const strip = page.locator('.skill-strip')
    await expect(strip.getByText('暂时连不上 Milo Cloud，连上后自动同步')).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
    await expect(page.locator('.skill-sync-badge')).toHaveCount(0)
    await expect(page.getByRole('switch')).toHaveCount(0)
    await strip.getByRole('button', { name: '重新连接' }).click()
    // 重新连接只重新检查，不上传。
    await expect(page.getByRole('dialog')).toHaveCount(0)
    expect(counts.syncs).toBe(0)
  })
}

test('Milo Cloud 没开放技能同步时说明原因', async ({ page }) => {
  await openLocalSkills(page, 1280, true, { state: 'disabled' })
  const strip = page.locator('.skill-strip')
  await expect(strip.getByText('Milo Cloud 没有开放技能同步')).toBeVisible()
  await expect(strip.getByRole('button', { name: '重新连接' })).toHaveCount(0)
  await expect(page.locator('.skill-sync-badge')).toHaveCount(0)
})

// 新用户：技能默认不同步，后台不上传；第一次打开开关先看隐私说明，取消什么都不传，同意后只同步这一个，之后不再询问。
for (const width of [1280, 390]) {
  test(`技能默认不同步，第一次同步先说明隐私 ${width}`, async ({ page }) => {
    const { included, counts } = await openLocalSkills(page, width, true, undefined, true)
    const strip = page.locator('.skill-strip')
    await expect(strip.getByRole('status')).toContainText('技能默认不同步')
    await expect(strip.getByRole('button', { name: /同步更新|已是最新/ })).toHaveCount(0)
    const cards = page.locator('.task-flow-grid').first().locator('article')
    const card = (name: string) => cards.filter({ has: page.getByRole('heading', { name, exact: true }) })
    await expect(card('feishu-cli')).toContainText('未同步')
    await expect(card('feishu-cli').getByRole('switch')).toHaveAttribute('aria-checked', 'false')

    await card('feishu-cli').getByRole('switch').click()
    const dialog = page.getByRole('dialog', { name: '同步技能前，请先了解' })
    await expect(dialog).toBeVisible()
    await expect(dialog).toContainText('只上传你选中的技能')
    await expect(dialog).toContainText('审核用掉的 token 计入你的用量')
    await expect(dialog).toContainText('不会自动同步')
    await page.screenshot({ path: test.info().outputPath(`skill-privacy-${width}.png`) })
    if (process.env.SYNC_SHOTS) await page.screenshot({ path: `${process.env.SYNC_SHOTS}/skill-privacy-${width}.png` })
    await dialog.getByRole('button', { name: '取消' }).click()
    await expect(dialog).toHaveCount(0)
    expect(counts.privacy).toBe(0)
    expect(included).toEqual([])
    await expect(card('feishu-cli').getByRole('switch')).toHaveAttribute('aria-checked', 'false')

    await card('feishu-cli').getByRole('switch').click()
    await dialog.getByRole('button', { name: '同意并同步' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(card('feishu-cli').getByRole('switch')).toHaveAttribute('aria-checked', 'true')
    await expect(card('feishu-cli')).toContainText('已同步')
    expect(counts.privacy).toBe(1)
    expect(included).toEqual([{ key: 'skill||feishu-cli', included: true }])
    await expect(strip.getByRole('status')).toContainText('已选 1 / 7 · 已同步 1')

    // 第二个技能：不再弹窗。
    await card('broken').getByRole('switch').click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect.poll(() => included.length).toBe(2)
    expect(counts.syncs).toBe(0)
    await page.screenshot({ path: test.info().outputPath(`skill-opt-in-${width}.png`), fullPage: true })
    if (process.env.SYNC_SHOTS) await page.screenshot({ path: `${process.env.SYNC_SHOTS}/skill-opt-in-${width}.png`, fullPage: true })
  })
}
