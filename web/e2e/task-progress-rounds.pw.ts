import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import type { Task, TaskEvent } from '../src/task/model'

// 聊了好几轮的任务：进度图只画最近一轮新加的项和以前没做完的项，一轮一张卡片，用「上一轮 / 下一轮」翻；结果也按轮分在各张卡片里。
// 只用 GET 桩数据，不连后端。
const shots = resolve(process.cwd(), '../.milo/tasks/progress-rounds')
const start = Date.parse('2026-12-01T09:00:00Z')
const time = (seconds: number) => new Date(start + seconds * 1000).toISOString()

type Item = { id: string; name: string; round?: number; status?: string; depends_on?: string[]; result?: { delivered: string } }
function fixture(plan: Item[], asks: string[]): Task {
  const events: TaskEvent[] = []
  for (const ask of asks) {
    events.push({ seq: events.length + 1, kind: 'user', text: ask, time: time(events.length * 60) })
    events.push({ seq: events.length + 1, kind: 'started', time: time(events.length * 60) })
  }
  return { id: 'rounds', name: '上线 Milo Cloud', goal: asks[0], status: 'running', session: 's', rounds: asks.length, created_at: time(0), updated_at: time(events.length * 60), decisions: [], events,
    plan: plan.map(item => ({ depends_on: [], status: 'pending', ...item })) } as unknown as Task
}

async function open(page: Page, task: Task) {
  await page.clock.setFixedTime(new Date(start + task.events.length * 60 * 1000 + 5000))
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'rounds') })
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === `/api/tasks/${task.id}`) return route.fulfill({ json: { task, active: true } })
    }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto('/')
  await expect(page.locator('.progress-graph-head')).toBeVisible()
}

const done = (id: string, name: string, round: number, depends_on: string[] = []): Item => ({ id, name, round, depends_on, status: 'completed', result: { delivered: `${name}，已验收。` } })
const long: Item[] = [
  done('explain', '讲清自动更新机制', 1), done('steps', '列出启用自动更新的步骤', 1, ['explain']), done('key', '生成更新签名密钥', 1),
  done('pack', '打出带自动更新的安装包', 2, ['key']), done('commit', '把代码提交到本地主分支', 2, ['pack']), { id: 'notarize', name: '给安装包做公证', round: 2, status: 'blocked', depends_on: ['pack'] },
  done('backup', '加上自动备份和恢复脚本', 3), done('cloud', '上线美服 Milo Cloud', 3), done('hourly', '线上每小时自动备份', 3, ['backup', 'cloud']),
  done('site', '官网下载改为去 GitHub', 4), { id: 'hero', name: '精简官网首屏', round: 4, status: 'in_progress', depends_on: ['site'] }, { id: 'visual', name: '重做官网视觉', round: 4, depends_on: ['hero'] },
]
const asks = ['讲一下自动更新怎么做', '打一版带自动更新的安装包', '把 Milo Cloud 上线到美服，并加备份', '官网下载改成去 GitHub，再精简首屏']

// 切换轮次的按钮在岛上，结果右边；岛上的标题、说明、计数、结果数都跟着选中的那一轮。
const pager = (page: Page) => page.locator('.progress-graph-switch')
const nodes = (page: Page) => page.locator('.progress-graph-card .pnode:not(.is-result)')

test('展开是当前这一轮的卡片：图里只有最近一轮和以前没做完的项，头部只数这些', async ({ page }) => {
  await open(page, fixture(long, asks))
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-right')).toContainText('本轮 1/4')
  await head.hover()
  await expect(page.locator('.progress-graph-head')).toContainText('本轮')
  await expect(pager(page).locator('.progress-graph-switch-count')).toHaveText('4/4')
  await expect(pager(page).getByRole('button', { name: '下一轮' })).toBeDisabled()
  await expect(nodes(page)).toHaveCount(4)
  await expect(page.locator('.pnode', { hasText: '精简官网首屏' })).toHaveClass(/is-active/)
  await expect(page.locator('.pnode', { hasText: '给安装包做公证' })).toHaveClass(/is-wait/)
  await expect(page.locator('.pnode', { hasText: '讲清自动更新机制' })).toHaveCount(0)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'card-current.png') })
})

test('点「上一轮」一张张翻到以前各轮，写着那一轮用户说了什么；能翻回最新', async ({ page }) => {
  await open(page, fixture(long, asks))
  await page.locator('.progress-graph-head').hover()
  const previous = pager(page).getByRole('button', { name: '上一轮' }), next = pager(page).getByRole('button', { name: '下一轮' })
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 3 轮')
  await expect(page.locator('.progress-graph-head')).toContainText('上线到美服')
  await expect(pager(page).locator('.progress-graph-switch-count')).toHaveText('3/4')
  // 翻轮次只换岛上的标题和计数，不自动展开详情（停在上下按钮上也不展开）；要看再停到标题上。
  await expect(page.locator('.progress-graph-head')).toHaveAttribute('aria-expanded', 'false')
  await page.locator('.progress-graph-head .progress-graph-title').hover()
  await expect(page.locator('.progress-graph-head')).toHaveAttribute('aria-expanded', 'true')
  await expect(nodes(page)).toHaveCount(3)
  await expect(page.locator('.progress-graph-card .pnode.is-result')).toHaveClass(/is-done/)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'card-previous.png') })
  await previous.click()
  await expect(nodes(page)).toHaveCount(2)
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 1 轮')
  await expect(previous).toBeDisabled()
  await page.locator('.progress-graph-head .progress-graph-title').hover()
  await page.locator('.pnode', { hasText: '讲清自动更新机制' }).hover()
  await expect(page.locator('.progress-graph-caption')).toContainText('讲清自动更新机制，已验收。')
  await next.click(); await next.click(); await next.click()
  await expect(page.locator('.progress-graph-head')).toContainText('本轮')
  await expect(nodes(page)).toHaveCount(4)
})

// 一份文件改过四版（第 1 轮一版、第 3 轮两版、第 4 轮一版），外加第 4 轮登记的一个链接。
function withResults(task: Task) {
  const version = (n: number, round: number) => ({ id: `a${n}`, output_id: 'report', name: '方案.md', sha256: `h${n}`, size: n * 1000, evidence_id: `e${n}`, created_at: time(round * 100), round })
  const artifacts = [version(1, 1), version(2, 3), version(3, 3), version(4, 4)]
  Object.assign(task, { artifacts, outputs: [
    { id: 'report', type: 'file', title: '方案.md', node_id: 'steps', artifact_id: 'a4', size: 4000, versions: artifacts.map(item => ({ artifact_id: item.id, size: item.size, created_at: item.created_at, round: item.round })) },
    { id: 'site', type: 'link', title: '官网', url: 'https://example.com/', node_id: 'site' },
  ] })
  return task
}

test('结果跟着卡片走：当前只列最新版、没有以前各轮的版本；以前各轮的卡片里是那一轮交付的版本', async ({ page }) => {
  await open(page, withResults(fixture(long, asks)))
  await page.locator('.progress-graph-results').click()
  const list = page.locator('.progress-graph-body .task-output')
  await expect(list).toHaveCount(2)
  await expect(list.nth(0)).toContainText('方案.md')
  await expect(page.locator('.progress-graph-body')).not.toContainText('个版本')
  await expect(page.locator('.progress-graph-body .task-output-versions')).toHaveCount(0)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'results-latest.png') })
  const previous = pager(page).getByRole('button', { name: '上一轮' })
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 3 轮')
  await expect(list).toHaveCount(1)
  await expect(list.first()).toContainText('第 3 版')
  // 那一轮自己改过两版：版本列表留在这张卡片里，照旧能打开和删除。
  await expect(page.getByRole('button', { name: '2 个版本 · 方案.md' })).toBeVisible()
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'results-round-3.png') })
  // 第 2 轮没有结果：还是留在结果里，一行灰字写明没有，不跳到流程图，也没有按钮。
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 2 轮')
  await expect(page.locator('.progress-graph-empty')).toHaveText('第 2 轮没有交付结果')
  await expect(page.locator('.progress-graph-card')).toHaveCount(0)
  await expect(page.locator('.progress-graph-body button')).toHaveCount(0)
  // 样式要真的生效：居中的小号灰字，不是浏览器默认样式。
  expect(await page.locator('.progress-graph-empty').evaluate(el => [getComputedStyle(el).textAlign, getComputedStyle(el).margin])).toEqual(['center', '0px'])
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'results-empty-round.png') })
  // 再往前翻仍是结果：第 1 轮交付的第 1 版。
  await previous.click()
  await expect(list).toHaveCount(1)
  await expect(list.first()).toContainText('第 1 版')
  // 第 2 轮的图里「结果」点不开。
  await pager(page).getByRole('button', { name: '下一轮' }).click()
  await page.keyboard.press('Escape')
  await page.locator('.progress-graph-head .progress-graph-title').hover()
  await expect(nodes(page)).toHaveCount(2)
  await expect(page.locator('.progress-graph-card .pnode.is-result')).not.toHaveClass(/is-clickable/)
  // 第 1 轮：点图里的「结果」看那一轮交付的第 1 版。
  await previous.click()
  await page.locator('.progress-graph-head .progress-graph-title').hover()
  await page.locator('.progress-graph-card .pnode.is-result').click()
  await expect(list).toHaveCount(1)
  await expect(list.first()).toContainText('第 1 版')
})

test('只有一轮、或旧任务没有轮次时照旧只有一张图，没有翻页', async ({ page }) => {
  // 旧任务：清单项没有轮次，任务也没有轮次计数。
  const task = fixture(long.slice(0, 3).map(item => ({ ...item, round: undefined })), asks.slice(0, 1))
  delete task.rounds
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-right')).toContainText('3/3')
  await expect(head.locator('.progress-graph-right')).not.toContainText('本轮')
  await head.hover()
  await expect(page.locator('.pnode:not(.is-result)')).toHaveCount(3)
  await expect(pager(page)).toHaveCount(0)
})

test('上一轮都做完后又来一条消息、这一轮还没加清单项：进度条换成这一轮，不再写上一轮的几分之几；上一轮在前一张卡片', async ({ page }) => {
  const task = fixture(long.slice(0, 3), asks.slice(0, 2))
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-title')).toHaveText('在做')
  await expect(head.locator('.progress-graph-right')).not.toContainText('3/3')
  await head.hover()
  await expect(pager(page).locator('.progress-graph-switch-count')).toHaveText('2/2')
  await expect(nodes(page)).toHaveCount(0)
  await expect(page.locator('.progress-graph-caption')).toContainText('这一轮没加新清单项')
  await pager(page).getByRole('button', { name: '上一轮' }).click()
  await head.locator('.progress-graph-title').hover()
  await expect(nodes(page)).toHaveCount(3)
})

test('这一轮没加清单项但 Agent 列了待办：当前这张卡片是待办，上一轮在前一张', async ({ page }) => {
  const task = fixture(long.slice(0, 3), asks.slice(0, 2))
  task.events.push({ seq: task.events.length + 1, kind: 'todos', time: time(task.events.length * 60), todos: [{ id: '1', text: '改对比表里的旧说法', status: 'in_progress' }, { id: '2', text: '重读一遍报告', status: 'pending' }] } as TaskEvent)
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-meta')).toContainText('改对比表里的旧说法')
  await head.hover()
  await expect(page.locator('.progress-graph-card .progress-graph-todos li')).toHaveCount(2)
  await pager(page).getByRole('button', { name: '上一轮' }).click()
  await head.locator('.progress-graph-title').hover()
  await expect(nodes(page)).toHaveCount(3)
})

test('加了清单项才开新卡片：只是补充、修改的消息并进前一张，它们改出的版本也在前一张的结果里', async ({ page }) => {
  // 第 1、2、5 条消息各加了清单项；第 3、4 条只是让改方案，各归档了一版。
  const plan: Item[] = [done('explain', '讲清自动更新机制', 1), done('pack', '打出带自动更新的安装包', 2), { id: 'site', name: '官网下载改为去 GitHub', round: 5, status: 'in_progress' }]
  const task = fixture(plan, ['讲一下自动更新怎么做', '打一版带自动更新的安装包', '方案里补上回滚步骤', '再把签名那段写细一点', '官网下载改成去 GitHub'])
  const version = (n: number, round: number) => ({ id: `a${n}`, output_id: 'report', name: '方案.md', sha256: `h${n}`, size: n * 1000, evidence_id: `e${n}`, created_at: time(round * 100), round })
  const artifacts = [version(1, 1), version(2, 3), version(3, 4), version(4, 5)]
  Object.assign(task, { artifacts, outputs: [{ id: 'report', type: 'file', title: '方案.md', node_id: 'explain', artifact_id: 'a4', size: 4000, versions: artifacts.map(item => ({ artifact_id: item.id, size: item.size, created_at: item.created_at, round: item.round })) }] })
  await open(page, task)
  await page.locator('.progress-graph-head').hover()
  // 五条消息只有三张卡片，没有只剩「结果」一个节点的卡片。
  await expect(pager(page).locator('.progress-graph-switch-count')).toHaveText('3/3')
  const previous = pager(page).getByRole('button', { name: '上一轮' })
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 2 轮')
  await expect(page.locator('.progress-graph-head')).toContainText('打一版带自动更新的安装包')
  await expect(page.locator('.progress-graph-head')).toContainText('含 2 条后续消息')
  await expect(nodes(page)).toHaveCount(1)
  await page.locator('.progress-graph-head .progress-graph-title').hover()
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'batch-card.png') })
  await page.locator('.progress-graph-card .pnode.is-result').click()
  const list = page.locator('.progress-graph-body .task-output')
  await expect(list).toHaveCount(1)
  await expect(list.first()).toContainText('第 3 版')
  await expect(page.getByRole('button', { name: '2 个版本 · 方案.md' })).toBeVisible()
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'batch-results.png') })
  await previous.click()
  await expect(page.locator('.progress-graph-head')).not.toContainText('后续消息')
  await expect(list.first()).toContainText('第 1 版')
})

test('以前归档的版本没有轮次记录、轮次也是后来才开始记的：按归档时间分到各自那一张卡片', async ({ page }) => {
  // 四条消息里只有后两条有编号（第 1、2 轮），前两条时的清单项没有轮次。
  const plan = long.map(item => ({ ...item, round: (item.round || 0) <= 2 ? undefined : (item.round || 0) - 2 }))
  const task = withResults(fixture(plan, asks))
  task.rounds = 2
  for (const artifact of task.artifacts || []) delete artifact.round
  for (const output of task.outputs || []) for (const version of output.versions || []) delete version.round
  await open(page, task)
  await page.locator('.progress-graph-results').click()
  const list = page.locator('.progress-graph-body .task-output')
  await expect(pager(page).locator('.progress-graph-switch-count')).toHaveText('3/3')
  await expect(page.locator('.progress-graph-body')).not.toContainText('个版本')
  const previous = pager(page).getByRole('button', { name: '上一轮' })
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 1 轮')
  await expect(page.locator('.progress-graph-head')).toContainText('上线到美服')
  await expect(list.first()).toContainText('第 3 版')
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('更早')
  await expect(list).toHaveCount(1)
  await expect(list.first()).toContainText('第 1 版')
})

test('老任务：轮次是后来才开始记的，后端给了每一轮的开始时间和各项开始的轮次，清单项和各版结果都分到各自那一轮', async ({ page }) => {
  // 四条消息里只有最后一条有编号（记成第 1 轮）；前三轮的清单项没有轮次，靠 item_rounds；各版文件没有轮次，靠归档时间。
  const plan = long.map(item => ({ ...item, round: item.round === 4 ? 1 : undefined }))
  const task = withResults(fixture(plan, asks))
  for (const artifact of task.artifacts || []) delete artifact.round
  for (const output of task.outputs || []) for (const version of output.versions || []) delete version.round
  Object.assign(task, { rounds: 1, round_starts: task.events.filter(event => event.kind === 'user').map(event => event.time), item_rounds: Object.fromEntries(long.filter(item => (item.round || 0) < 4).map(item => [item.id, item.round])) })
  await open(page, task)
  const head = page.locator('.progress-graph-head')
  await expect(head.locator('.progress-graph-right')).toContainText('本轮 1/4')
  await page.locator('.progress-graph-results').click()
  await expect(pager(page).locator('.progress-graph-switch-count')).toHaveText('4/4')
  const list = page.locator('.progress-graph-body .task-output')
  const previous = pager(page).getByRole('button', { name: '上一轮' })
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 3 轮')
  await expect(page.locator('.progress-graph-head')).toContainText('上线到美服')
  await expect(list.first()).toContainText('第 3 版')
  await previous.click()
  await expect(page.locator('.progress-graph-empty')).toHaveText('第 2 轮没有交付结果')
  await previous.click()
  await expect(page.locator('.progress-graph-head')).toContainText('第 1 轮')
  await expect(list.first()).toContainText('第 1 版')
})

test('岛上切换轮次：标题、几项完成和结果数都换成那一轮的，没有结果显示 0；收起后还停在选中的那一轮', async ({ page }) => {
  await open(page, withResults(fixture(long, asks)))
  const head = page.locator('.progress-graph-head')
  const count = page.locator('.progress-graph-results .count')
  await expect(count).toHaveText('2')
  await page.waitForTimeout(300)
  await head.screenshot({ path: resolve(shots, 'island-current.png') })
  const previous = pager(page).getByRole('button', { name: '上一轮' })
  await previous.click()
  await expect(head.locator('.progress-graph-title')).toHaveText('第 3 轮 · 做好了')
  await expect(head.locator('.progress-graph-meta')).toContainText('上线到美服')
  await expect(head.locator('.progress-graph-right')).toContainText('3/3')
  await expect(count).toHaveText('1')
  await expect(nodes(page)).toHaveCount(3)
  await page.waitForTimeout(400)
  await page.screenshot({ path: resolve(shots, 'island-round-3.png') })
  await previous.click()
  await expect(head.locator('.progress-graph-title')).toHaveText('第 2 轮 · 做好了')
  await expect(count).toHaveText('0')
  await expect(page.locator('.progress-graph-results')).toHaveClass(/is-empty/)
  await page.waitForTimeout(300)
  await head.screenshot({ path: resolve(shots, 'island-round-2-empty.png') })
  // 收起再展开还是第 2 轮。
  await page.mouse.move(5, 790)
  await page.keyboard.press('Escape')
  await expect(page.locator('.progress-graph')).not.toHaveClass(/is-open/)
  await expect(head.locator('.progress-graph-title')).toHaveText('第 2 轮 · 做好了')
  await pager(page).getByRole('button', { name: '下一轮' }).click()
  await pager(page).getByRole('button', { name: '下一轮' }).click()
  await expect(head.locator('.progress-graph-title')).toContainText('精简官网首屏')
  await expect(count).toHaveText('2')
})

test('当前这一轮的结果只算这一批的：以前各轮交付、这一轮没再动过的不列在这里', async ({ page }) => {
  const task = withResults(fixture(long, asks))
  // 第 1 轮交付的一份文件，之后没再改过。
  task.artifacts!.push({ id: 'b1', output_id: 'old', name: '旧说明.md', sha256: 'hb', size: 500, evidence_id: 'eb', created_at: time(100), round: 1 } as never)
  task.outputs!.push({ id: 'old', type: 'file', title: '旧说明.md', node_id: 'explain', artifact_id: 'b1', size: 500, versions: [{ artifact_id: 'b1', size: 500, created_at: time(100), round: 1 }] })
  await open(page, task)
  const count = page.locator('.progress-graph-results .count')
  await expect(count).toHaveText('2')
  await page.locator('.progress-graph-results').click()
  const list = page.locator('.progress-graph-body .task-output')
  await expect(list).toHaveCount(2)
  await expect(page.locator('.progress-graph-body')).not.toContainText('旧说明.md')
  await page.waitForTimeout(300)
  await page.screenshot({ path: resolve(shots, 'results-current-only.png') })
  const previous = pager(page).getByRole('button', { name: '上一轮' })
  await previous.click(); await previous.click(); await previous.click()
  await expect(count).toHaveText('2')
  await expect(page.locator('.progress-graph-body')).toContainText('旧说明.md')
})

test('切了轮次再点「结果」是看那一轮的结果，不会把浮层收起；再点一次才收起', async ({ page }) => {
  await open(page, withResults(fixture(long, asks)))
  await pager(page).getByRole('button', { name: '上一轮' }).click()
  const pill = page.locator('.progress-graph-results')
  await pill.hover()
  await pill.click()
  await expect(page.locator('.progress-graph')).toHaveClass(/is-open/)
  await expect(page.locator('.progress-graph-body .task-output')).toHaveCount(1)
  await pill.click()
  await page.mouse.move(5, 790)
  await expect(page.locator('.progress-graph')).not.toHaveClass(/is-open/)
})

test('进度条头部不显示用时，只有完成数', async ({ page }) => {
  await open(page, fixture(long, asks))
  const right = page.locator('.progress-graph-head .progress-graph-right')
  await expect(right).toContainText('本轮')
  await expect(right).not.toContainText(/分|小时|秒/)
  await page.waitForTimeout(300)
  await page.locator('.progress-graph').screenshot({ path: '/tmp/milo-repro/progress-head.png' })
})
