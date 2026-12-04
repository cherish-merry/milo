import { readFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'
import type { Task } from '../src/task/model'

// 统一文件预览（照 multica 的交互，用户 12-04）：深色全屏、顶栏文件名 + 类型大小、第几个 / 共几个、左右切换；
// md 排版、csv 表格、json 树 / 源码、网页（设备宽度、源码）、代码高亮、图片、没法预览的给打开按钮。
const at = '2026-12-04T09:00:00Z'
const PNG = 'iVBORw0KGgoAAAANSUhEUgAAAEAAAAAgCAIAAAAt/+nTAAAAOUlEQVR4nO3OMQEAAAjDMMC/56ECjiQKmp0BAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAD4bOEhAAEsK2IiAAAAAElFTkSuQmCC'
const files: [string, string, string | Buffer][] = [
  ['sample.md', '示例 Markdown', '# 示例 Markdown 文档\n\n这是一个用于预览的 **Markdown** 文件。行内公式 $E=mc^2$。\n\n```mermaid\ngraph LR\n  A[提需求] --> B[看结果]\n```\n\n- 列表项一\n- 列表项二\n\n| 字段 | 值 |\n| --- | --- |\n| 名称 | 示例 |\n| 状态 | 进行中 |\n\n```go\nfmt.Println("hello, milo")\n```\n'],
  ['sample.csv', '示例表格', 'id,任务,负责人,状态,优先级\n1,搭建项目看板,Mika,进行中,高\n2,整理目标清单,陈可卓,待办,中\n10,"接入 weflow, 仓库",Mika,已完成,低\n'],
  ['sample.json', '示例数据', JSON.stringify({ project: '示例项目', owner: 'Mika', issues: [{ id: 1, title: '搭建项目看板', status: 'in_progress', priority: 'high' }, { id: 2, title: '整理目标清单', status: 'todo', priority: 'medium' }] })],
  ['sample.html', '示例网页', '<!doctype html><html><body style="font-family:sans-serif;padding:24px"><div style="border:1px solid #ddd;border-radius:8px;padding:16px;max-width:420px"><h1>示例 HTML 页面</h1><p>这是一个用于预览的 HTML 文件。</p><button onclick="this.textContent=\'点到了\'">点我试试</button></div></body></html>'],
  ['report.py', '脚本', 'import json\n\n# 读取数据\ndef load(path: str) -> dict:\n    with open(path) as f:\n        return json.load(f)\n\nprint(load("data.json")["owner"])\n'],
  ['chart.png', '图表', Buffer.from(PNG, 'base64')],
  ['guide.pdf', '说明', readFileSync(new URL('./fixtures/two-pages.pdf', import.meta.url))],
  ['方案.docx', '方案文档', 'PK...'],
]
const task = {
  id: 'fp', name: '整理项目资料', goal: '整理', status: 'paused', session: 's', created_at: at, updated_at: at, decisions: [], plan_state: 'done',
  plan: [{ id: 'a', name: '整理资料', status: 'completed', depends_on: [] }],
  artifacts: files.map(([name, , body], i) => ({ id: `a${i}`, output_id: `o${i}`, name, size: Buffer.byteLength(body), sha256: `s${i}`, evidence_id: 'e', created_at: at })),
  outputs: files.map(([name, title, body], i) => ({ id: `o${i}`, title, type: 'file', path: name, node_id: 'a', artifact_id: `a${i}`, size: Buffer.byteLength(body), versions: [{ artifact_id: `a${i}`, size: Buffer.byteLength(body), created_at: at }] })),
  events: [{ seq: 1, kind: 'user', text: '整理', time: at }, { seq: 2, kind: 'completed', time: at }],
} as unknown as Task

for (const width of [1440, 390]) test(`统一文件预览 ${width}`, async ({ page }, info) => {
  await page.setViewportSize({ width, height: 900 })
  await page.addInitScript(() => { localStorage.clear(); localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 'fp') })
  const opened: string[] = []
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/runtimes') return route.fulfill({ json: { runtimes: [] } })
      if (path === '/api/tasks') return route.fulfill({ json: [task] })
      if (path === '/api/tasks/fp') return route.fulfill({ json: { task, active: false } })
      const id = path.match(/\/artifacts\/a(\d+)$/)?.[1]
      if (id) { const body = files[Number(id)][2]; return route.fulfill({ contentType: files[Number(id)][0].endsWith('.png') ? 'image/png' : 'text/plain', body }) }
    }
    const open = path.match(/\/artifacts\/(a\d+)\/open$/)?.[1]
    if (open) { opened.push(open); return route.fulfill({ json: { path: '/x', revealed: false } }) }
    await route.fulfill({ status: 501, json: { error: 'blocked' } })
  })
  await page.goto('/')
  await page.locator('.progress-graph-results').click()
  await page.locator('.progress-graph-body .task-output-title', { hasText: '示例 Markdown' }).click()
  const dialog = page.getByRole('dialog', { name: /预览 · / })
  const next = dialog.getByRole('button', { name: '下一个' })
  await page.waitForTimeout(300) // 等淡入做完再截图
  const shot = (name: string) => page.screenshot({ path: info.outputPath(`fp-${name}-${width}.png`) })

  // md：排版、表格、代码高亮；计数 1 / 7（手机上不显示计数）
  await expect(dialog.locator('.fp-file strong')).toHaveText('示例 Markdown.md')
  await expect(dialog.locator('.fp-file small')).toContainText('MD · ')
  if (width > 720) await expect(dialog.locator('.fp-count')).toHaveText('1 / 8')
  await expect(dialog.locator('.fp-markdown h1')).toHaveText('示例 Markdown 文档')
  await expect(dialog.locator('.fp-markdown table td').first()).toHaveText('名称')
  await expect(dialog.locator('.fp-markdown pre .hljs-string')).toHaveText('"hello, milo"')
  await expect(dialog.locator('.fp-markdown .katex').first()).toBeVisible()
  await expect(dialog.locator('.fp-mermaid svg')).toBeVisible({ timeout: 15000 })
  await expect(dialog.getByRole('button', { name: '上一个' })).toBeDisabled()
  await shot('md')

  // csv：表格、数字列右对齐、点表头排序、引号里的逗号
  await next.click()
  await expect(dialog.locator('.fp-table tbody tr')).toHaveCount(3)
  await expect(dialog.locator('.fp-table footer')).toHaveText('3 行 · 5 列')
  await expect(dialog.locator('.fp-table tbody tr').nth(2).locator('td').nth(2)).toHaveText('接入 weflow, 仓库')
  await dialog.getByRole('button', { name: 'id', exact: true }).click()
  await dialog.getByRole('button', { name: /^id/ }).click()
  await expect(dialog.locator('.fp-table tbody tr').first().locator('td').nth(1)).toHaveText('10')
  await shot('csv')

  // json：树（第二层的对象收起成一行概要）→ 源码
  await page.keyboard.press('ArrowRight')
  await expect(dialog.locator('.fp-json')).toContainText('issues')
  await expect(dialog.locator('.fp-json')).toContainText('2 项')
  await expect(dialog.locator('.fp-json-summary').first()).toContainText('title: "搭建项目看板"')
  await shot('json')
  await dialog.getByRole('button', { name: '源码' }).click()
  await expect(dialog.locator('.fp-code-body .hljs-attr').first()).toHaveText('"project"')
  await dialog.getByRole('button', { name: '树形' }).click()

  // html：隔离框里能跑脚本；切手机宽度、看源码
  await next.click()
  const frame = dialog.frameLocator('iframe')
  await expect(frame.getByRole('heading', { name: '示例 HTML 页面' })).toBeVisible()
  await frame.getByRole('button', { name: '点我试试' }).click()
  await expect(frame.getByRole('button', { name: '点到了' })).toBeVisible()
  expect(await dialog.locator('iframe').getAttribute('sandbox')).toBe('allow-scripts allow-pointer-lock')
  await shot('html')
  await dialog.getByRole('button', { name: '手机宽度' }).click()
  await expect(dialog.locator('.fp-html-device')).toBeVisible()
  await expect(frame.getByRole('heading', { name: '示例 HTML 页面' })).toBeVisible()
  await shot('html-phone')
  await dialog.getByRole('button', { name: '源码' }).click()
  await expect(dialog.locator('.fp-code-body .hljs-tag').first()).toBeVisible()

  // 代码：高亮 + 行号，换行开关
  await next.click()
  await expect(dialog.locator('.fp-code-body .hljs-keyword').first()).toHaveText('import')
  await expect(dialog.locator('.fp-code-lines')).toContainText('9')
  await shot('code')

  // 图片
  await next.click()
  await expect(dialog.locator('.fp-imageview img')).toBeVisible()
  await dialog.getByRole('button', { name: '放大' }).click()
  await expect(dialog.locator('.fp-imageview .fp-pdf-scale')).not.toHaveText('100%')
  await shot('image')

  // PDF：pdf.js 画出页面，第 1 / 2 页，可以缩放
  await next.click()
  await expect(dialog.locator('.fp-pdf .page canvas').first()).toBeVisible({ timeout: 15000 })
  await expect(dialog.locator('.fp-pdf-page')).toHaveText('1 / 2')
  const before = await dialog.locator('.fp-pdf-scale').textContent()
  await dialog.getByRole('button', { name: '放大' }).click()
  await expect(dialog.locator('.fp-pdf-scale')).not.toHaveText(before!)
  await shot('pdf')

  // 没法预览：卡片 + 用默认应用打开
  await next.click()
  await expect(dialog.locator('.fp-unsupported')).toContainText('这种文件没法在这里预览')
  await dialog.locator('.fp-unsupported').getByRole('button', { name: '用默认应用打开' }).click()
  await expect.poll(() => opened).toEqual(['a7'])
  await expect(next).toBeDisabled()
  await shot('unsupported')

  // Esc 只关预览，结果浮层还在
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('.progress-graph-body .is-results')).toBeVisible()
})
