import { test, expect } from '@playwright/test'
import { mkdirSync } from 'node:fs'
for (const mobile of [false, true]) test(`工作空间完整交互 ${mobile ? '手机' : '桌面'}`, async ({ page }, info) => {
  await page.setViewportSize(mobile ? { width: 390, height: 844 } : { width: 1440, height: 1000 })
  await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN') })
  const directories = [{ id: 'space-a', name: '设计方案', path: '/mock/设计方案', updated_at: '2026-10-13' }, { id: 'space-b', name: '开发项目', path: '/mock/开发项目', updated_at: '2026-10-12' }]
  let task: any, payload: any, stopped = false
  const uploads: string[] = []
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    // 已经在用的用户：首启引导完成过（还没有任务的新用户会先看到全屏启动引导，见 startup-guide.pw.ts）。
    if (path === '/api/settings/onboarding') return route.fulfill({ json: { completed_at: '2026-11-20T00:00:00Z', runtime: 'claude-code' } })
    if (path === '/api/runtimes') return route.fulfill({ json: { default_runtime: 'claude-code', runtimes: [{ id: 'claude-code', name: 'Claude Code', installed: true, available: true, task_capable: true }, { id: 'codex', name: 'Codex', installed: true, available: true, task_capable: true }] } })
    if (path === '/api/model-settings/codex/models') return route.fulfill({ json: { default_model: 'gpt-codex', models: [{ value: 'gpt-codex', display_name: 'GPT Codex' }] } })
    if (path === '/api/workspaces' && route.request().method() === 'GET') return route.fulfill({ json: { workspaces: directories, native_picker: false } })
    if (path === '/api/workspaces' && route.request().method() === 'POST') {
      expect(route.request().headers()['x-milo-workspace']).toBe('1')
      const body = route.request().postDataJSON(), item = { id: `new-space-${directories.length}`, name: body.name || '本地目录', path: body.path || '/mock/新空间', updated_at: '2026-10-13' }
      directories.unshift(item); return route.fulfill({ json: item })
    }
    if (path === '/api/tasks' && route.request().method() === 'GET') return route.fulfill({ json: task ? [task] : [] })
    if (path === '/api/tasks' && route.request().method() === 'POST') { payload = route.request().postDataJSON(); expect(route.request().headers()['x-milo-workspace']).toBe('1'); task = { id: 'mock-task', goal: payload.goal, runtime: payload.runtime, workspace: directories.find(item => item.id === payload.workspace_id), status: 'running', session: 'mock', events: [{ seq: 1, kind: 'user', text: payload.goal }], plan: [] }; return route.fulfill({ json: { task, active: true } }) }
    if (path === '/api/tasks/mock-task') return route.fulfill({ json: { task, active: !stopped } })
    if (path === '/api/tasks/mock-task/stop') { stopped = true; return route.fulfill({ json: {} }) }
    if (path === '/api/uploads' && route.request().method() === 'POST') { uploads.push(path); return route.fulfill({ json: { id: 'upload-1', name: '过大.png', size: 2 * 1024 * 1024 + 1, media_type: 'image/png' } }) }
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const input = page.locator('.composer textarea')
  await input.fill('保留这份草稿')
  await input.evaluate(element => {
    const bytes = Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aD1sAAAAASUVORK5CYII='), c => c.charCodeAt(0))
    const clipboard = new DataTransfer(); clipboard.items.add(new File([bytes], 'mock.png', { type: 'image/png' }))
    element.dispatchEvent(new ClipboardEvent('paste', { clipboardData: clipboard, bubbles: true, cancelable: true }))
  })
  await expect(page.getByRole('button', { name: '移除图片 1' })).toBeVisible()
  // 运行时随模型一起选：选 Codex 的模型，新任务就由 Codex 执行。
  await page.getByRole('button', { name: '选择模型', exact: true }).click()
  // 打开时停在当前运行时的模型列表；返回第一级，点 Codex 进入它的模型列表（即使只有一个模型）再选。
  await page.locator('.model-catalog').getByRole('button', { name: 'Codex（本机）', exact: true }).click()
  await page.locator('.model-catalog').getByRole('button', { name: 'GPT Codex', exact: true }).click()
  await expect(page.getByRole('button', { name: '选择模型', exact: true })).toContainText('GPT Codex')
  // 面板里还能接着选思考强度和权限，选完按 Esc 收起。
  await page.keyboard.press('Escape')
  await expect(page.locator('.model-catalog')).toHaveCount(0)
  await expect(input).toHaveValue('保留这份草稿')
  await expect(page.getByRole('button', { name: '移除图片 1' })).toBeVisible()
  // 超过单张图片上限（2 MiB）的图片不直接交给模型看，而是作为附件上传，由 Agent 按路径读取；已有图片和文本保留。
  await input.evaluate(element => {
    const clipboard = new DataTransfer(); clipboard.items.add(new File([new Uint8Array(2 * 1024 * 1024 + 1)], '过大.png', { type: 'image/png' }))
    element.dispatchEvent(new ClipboardEvent('paste', { clipboardData: clipboard, bubbles: true, cancelable: true }))
  })
  await expect(page.getByRole('button', { name: '移除附件 过大.png' })).toBeVisible()
  expect(uploads).toEqual(['/api/uploads'])
  await expect(page.getByRole('button', { name: '移除图片 1' })).toBeVisible()
  await expect(page.getByRole('button', { name: '移除图片 2' })).toHaveCount(0)
  await expect(input).toHaveValue('保留这份草稿')
  await page.getByRole('button', { name: '移除附件 过大.png' }).click()
  await expect(page.getByRole('button', { name: '移除附件 过大.png' })).toHaveCount(0)
  await page.getByRole('button', { name: '选择工作空间', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '工作空间', exact: true })).toBeVisible()
  await page.getByRole('textbox', { name: '搜索工作空间' }).fill('开发')
  await expect(page.getByRole('button', { name: /设计方案.*mock/ })).toHaveCount(0)
  await page.getByRole('button', { name: /开发项目.*mock/ }).click()
  await expect(input).toHaveValue('保留这份草稿')
  await page.getByRole('button', { name: '开发项目', exact: true }).click()
  await page.getByRole('button', { name: '新建工作空间', exact: true }).click()
  await page.getByRole('textbox', { name: /^名称/ }).fill('新建演示')
  await page.getByRole('button', { name: '创建', exact: true }).click()
  await page.getByRole('button', { name: '新建演示', exact: true }).click()
  await page.getByRole('button', { name: '打开本地文件夹', exact: true }).click()
  await expect(page.getByText(/浏览器不能读取本地绝对路径/)).toBeVisible()
  await page.getByRole('textbox', { name: '服务端绝对目录路径' }).fill('/mock/local')
  await page.getByRole('button', { name: '确认', exact: true }).click()
  await expect(input).toHaveValue('保留这份草稿')
  await page.locator('.workspace-trigger').click()
  const output = info.outputPath('workspace-acceptance'); mkdirSync(output, { recursive: true })
  await page.screenshot({ path: `${output}/${mobile ? 'mobile' : 'desktop'}-picker.png`, fullPage: true })
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: '发送', exact: true }).click()
  await expect(page.getByRole('button', { name: '停止', exact: true })).toBeVisible()
  expect(payload.workspace_id).toBe('new-space-3')
  expect(payload.flow_id).toBeUndefined()
  expect(payload.images).toHaveLength(1)
  expect(payload.runtime).toBe('codex')
  expect(payload.model).toBe('gpt-codex')
  await expect(page.locator('.model-trigger-runtime')).toContainText('Codex')
  await expect(page.getByRole('button', { name: '选择运行时', exact: true })).toHaveCount(0)
  await input.fill('运行时草稿')
  await page.locator('.workspace-trigger').click()
  await expect(page.getByText(/工作空间在任务创建后固定/)).toBeVisible()
  await expect(input).toHaveValue('运行时草稿')
  await page.screenshot({ path: `${output}/${mobile ? 'mobile' : 'desktop'}-locked.png`, fullPage: true })
  await page.keyboard.press('Escape')
  // 执行中输入框有内容时只有插话发送；清空后回到停止。
  await expect(page.getByRole('button', { name: '停止', exact: true })).toHaveCount(0)
  await input.fill('')
  await page.getByRole('button', { name: '停止', exact: true }).click()
  await expect.poll(() => stopped).toBe(true)
  await page.reload()
  await expect(page.locator('.model-trigger-runtime')).toContainText('Codex')
  await expect(page.getByRole('button', { name: '选择运行时', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '停止', exact: true })).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
})
