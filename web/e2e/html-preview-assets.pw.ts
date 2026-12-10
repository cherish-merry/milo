import { expect, test, type Page } from '@playwright/test'

// 网页结果引用了旁边的样式、脚本、图片（用户 12-07：官网首页预览没有样式）：预览时一起嵌进去，框仍然隔离。
const at = '2026-12-07T09:00:00Z', root = '/work/site/'
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAEAAAAAgCAIAAAAt/+nTAAAAOUlEQVR4nO3OMQEAAAjDMMC/56ECjiQKmp0BAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAD4bOEhAAEsK2IiAAAAAElFTkSuQmCC', 'base64')

async function preview(page: Page, html: string, files: Record<string, string | Buffer>) {
  const asked: string[] = []
  const task = { id: 'hp', name: '官网', goal: '官网', status: 'paused', session: 's', created_at: at, updated_at: at, decisions: [], plan_state: 'done',
    plan: [{ id: 'a', name: '官网', status: 'completed', depends_on: [] }],
    artifacts: [{ id: 'a0', output_id: 'o0', name: 'index.html', size: html.length, sha256: 's', evidence_id: 'e', created_at: at }],
    outputs: [{ id: 'o0', title: '官网首页', type: 'file', path: `${root}index.html`, node_id: 'a', artifact_id: 'a0', size: html.length, versions: [{ artifact_id: 'a0', size: html.length, created_at: at }] }],
    events: [{ seq: 1, kind: 'user', text: '官网', time: at }, { seq: 2, kind: 'completed', time: at }] }
  await page.addInitScript(() => { if (window.top !== window) return; localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'hp') })
  await page.route('**/api/**', route => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
    if (url.pathname === '/api/tasks') return route.fulfill({ json: [task] })
    if (url.pathname === '/api/tasks/hp') return route.fulfill({ json: { task, active: false } })
    if (url.pathname.endsWith('/artifacts/a0')) return route.fulfill({ contentType: 'text/plain; charset=utf-8', body: html })
    if (url.pathname === '/api/tasks/hp/files') {
      const path = url.searchParams.get('path')!; asked.push(path)
      const body = files[path.replace(root, '')]
      return body === undefined ? route.fulfill({ status: 404, json: { error: 'missing' } }) : route.fulfill({ contentType: 'text/plain; charset=utf-8', body })
    }
    return route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.goto('/')
  await page.locator('.progress-graph-results').click()
  await page.locator('.progress-graph-body .task-output-title', { hasText: '官网首页' }).click()
  return { asked, frame: page.frameLocator('.fp-html-stage iframe') }
}

test('网页引用的本地样式、脚本、图片在预览里生效', async ({ page }) => {
  const { asked, frame } = await preview(page, `<!doctype html><html><head><link rel="stylesheet" href="styles.css?v=2"><link rel="stylesheet" href="missing.css"></head>
    <body><h1>标题</h1><div class="bg"></div><img id="pic" src="/assets/a.png?v=1"><p id="out"></p><a href="other.html">别的页</a>
    <script src="one.js"></script><script src="two.js"></script></body></html>`, {
    'styles.css': '@import "css/base.css"; .bg{width:10px;height:10px;background:url(assets/a.png)}',
    'css/base.css': 'h1{color:rgb(1, 2, 3)} p{background-image:url("../assets/a.png")}',
    'assets/a.png': PNG,
    'one.js': 'window.word = "中文</script>"',
    'two.js': 'let same = "隔离"; try { same = parent.document.title } catch (e) {} document.getElementById("out").textContent = window.word + same',
  })
  await expect(frame.locator('h1')).toHaveCSS('color', 'rgb(1, 2, 3)')
  await expect(frame.locator('.bg')).toHaveCSS('background-image', /data:image\/png/)
  await expect(frame.locator('p')).toHaveCSS('background-image', /data:image\/png/)
  expect(await frame.locator('#pic').evaluate(img => (img as HTMLImageElement).naturalWidth)).toBe(64)
  // 脚本按顺序执行，仍然读不到 Milo 界面。
  await expect(frame.locator('#out')).toHaveText('中文</script>隔离')
  expect(await frame.locator('html').evaluate(() => document.compatMode)).toBe('CSS1Compat')
  // 只取页面用到的文件，链接到的别的页面不取（开发模式下加载会跑两遍，按文件去重）。
  expect([...new Set(asked)].sort()).toEqual(['assets/a.png', 'css/base.css', 'missing.css', 'one.js', 'styles.css', 'two.js'].map(name => root + name))
})

test('单文件网页照旧显示，不额外取文件', async ({ page }) => {
  const { asked, frame } = await preview(page, '<!doctype html><style>h1{color:rgb(9, 9, 9)}</style><h1>单文件</h1><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">', {})
  await expect(frame.locator('h1')).toHaveCSS('color', 'rgb(9, 9, 9)')
  expect(asked).toEqual([])
})
