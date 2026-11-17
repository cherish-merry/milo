import { expect, test } from '@playwright/test'
import type { Task, TaskQuestion, TaskSnapshot } from '../src/task/model'
import { ambientRead } from './ambient'
for (const width of [1440, 390]) test(`task failure disclosure and shell controls at ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 900 })
 await page.addInitScript(() => { localStorage.setItem('milo.locale', 'en'); localStorage.setItem('milo.task.selected', 'mock-failed') })
 const task: Task = { id: 'mock-failed', goal: 'Mock task', status: 'failed', session: '', created_at: '', updated_at: '', plan: [], events: [
  { seq: 1, time: '', kind: 'user', text: 'Create a mock file' },
  { seq: 2, time: '', kind: 'progress', progress: { Kind: 'text_delta', Tool: '', ToolUseID: '', Summary: '', Detail: 'Mock diagnostic narration', IsError: false } },
  { seq: 3, time: '', kind: 'progress', progress: { Kind: 'tool_result', Tool: 'Write', ToolUseID: 'write-1', Summary: 'Write mock.txt', Detail: 'Permission denied', IsError: true } },
  { seq: 4, time: '', kind: 'progress', progress: { Kind: 'denied', Tool: 'Write', ToolUseID: 'write-1', Summary: '', Detail: '', IsError: true } },
  { seq: 5, time: '', kind: 'failed', text: 'Execution was blocked by tool permissions; no completion claim was accepted.' },
 ] }
 await page.route('**/api/**', route => {
  expect(route.request().method()).toBe('GET')
  return route.fulfill({ json: new URL(route.request().url()).pathname === '/api/tasks' ? [task] : { task, active: false } })
 })
 await page.goto('/')
 const conversation = page.getByRole('region', { name: 'Task conversation' })
 await expect(conversation.getByText('Execution was blocked by tool permissions; no completion claim was accepted.')).toBeVisible()
 // 未授权的操作由助手在对话里说明：做了什么、没有执行、原因不明时不编造；界面不提供授权、重试按钮。
 await expect(conversation).toContainText('I was about to perform “Write”, but this step did not run. The runtime did not permit this operation and supplied no confirmed specific reason.')
 await expect(conversation.getByRole('button', { name: /approve|allow|retry/i })).toHaveCount(0)
 const process = conversation.getByRole('button', { name: /Completed 1 steps.*1 failed/ })
 await expect(process).toHaveAttribute('aria-expanded', 'false')
 await expect(conversation.getByText('Mock diagnostic narration')).toHaveCount(0)
 await process.click(); await expect(conversation.getByText('Mock diagnostic narration')).toBeVisible()
 const write = conversation.locator('.activity-tool', { hasText: 'Write' })
 await expect(write).toContainText('Denied'); await write.getByRole('button').click()
 // 拒绝事件没有附带说明时，保留工具结果里的原始错误。
 await expect(write.locator('.activity-evidence')).toContainText('Permission denied')
 await process.click(); await expect(process).toHaveAttribute('aria-expanded', 'false')
 const toggle = page.getByRole('button', { name: 'Toggle navigation' })
 await expect(toggle).toHaveAttribute('aria-expanded', width > 800 ? 'true' : 'false')
 await toggle.click(); await expect(toggle).toHaveAttribute('aria-expanded', width > 800 ? 'false' : 'true')
 if (width > 800) await toggle.click()
 await page.getByRole('button', { name: 'Settings', exact: true }).click()
 await page.getByRole('button', { name: 'General', exact: true }).click()
 await page.getByRole('combobox', { name: 'Language' }).selectOption('zh-CN')
 await page.getByRole('button', { name: '返回工作区', exact: true }).click()
 if (width < 800) await page.locator('.task-sidebar [aria-controls="task-list-panel"]').click()
 await expect(page.getByRole('button', { name: '展开或收起导航' })).toBeVisible()
 await expect(page.getByRole('button', { name: '计划 / 结果' })).toHaveCount(0)
 await expect(page.locator('.task-results-panel .flow-graph')).toHaveCount(0)
 await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
 await page.screenshot({ path: info.outputPath('mock-failure-plan-controls.png') })
})

for (const width of [1440, 390]) test(`task-first no-template lifecycle and isolation at ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 900 }); await page.addInitScript(() => localStorage.setItem('milo.locale', 'en'))
 const tasks: Task[] = [], writes: { path: string; body: any }[] = [], unexpected: string[] = []; const active = new Set<string>()
 // Agent 的澄清问题走提问接口（每个任务一张离线问题卡），回答后作为新消息继续。
 const questions = new Map<string, TaskQuestion[]>()
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname, method = route.request().method()
  if (path === '/api/runtimes' && method === 'GET') return route.fulfill({ json: { runtimes: [] } })
  // 任务流程本身不得调用 /api/tasks 以外的接口（界面外围的只读请求除外），更不能写。
  if (!path.startsWith('/api/tasks')) { if (!ambientRead(method, path)) unexpected.push(`${method} ${path}`); return route.abort() }
  if (path === '/api/tasks' && method === 'GET') return route.fulfill({ json: tasks })
  if (method === 'POST') writes.push({ path, body: route.request().postDataJSON() })
  if (path === '/api/tasks') {
   const body = route.request().postDataJSON(), id = `task-${tasks.length + 1}`
   const task: Task = { id, goal: body.goal, status: 'waiting_input', session: `session-${id}`, created_at: '', updated_at: '', plan: [{ id: 'inspect', name: 'Repository inspected', status: 'completed', result: { delivered: 'Mapped the source layout.' }, evidence: ['tool-1'] }], events: [{ seq: 1, time: '', kind: 'user', text: body.goal, images: body.images }, { seq: 2, time: '', kind: 'progress', progress: { Kind: 'tool_result', Tool: 'Read', ToolUseID: 'tool-1', Summary: 'Read source', Detail: 'Observed source contents', IsError: false } }, { seq: 3, time: '', kind: 'proposal', text: 'I inspected the source. Please choose a target.', proposal: { text: '', milestones: [] } }] }
   questions.set(id, [{ id: `q-${id}`, created_at: '', offline: true, questions: [{ id: 'platform', question: 'Which platform?', options: [{ label: 'Web' }, { label: 'Desktop' }], allow_other: true }] }])
   tasks.push(task); return route.fulfill({ status: 201, json: { task, active: false } satisfies TaskSnapshot })
  }
  const id = path.split('/')[3], task = tasks.find(t => t.id === id)!
  if (path.endsWith('/questions') && method === 'GET') return route.fulfill({ json: questions.get(id) || [] })
  if (path.endsWith('/answer')) { const body = route.request().postDataJSON(); questions.set(id, []); task.events.push({ seq: task.events.length + 1, time: '', kind: 'user', text: `Which platform? ${body.answers.platform.join(', ')}` }); task.status = 'running'; active.add(id); return route.fulfill({ json: { task, active: true } satisfies TaskSnapshot }) }
  if (path.endsWith('/messages')) { const body = route.request().postDataJSON(); task.events.push({ seq: task.events.length + 1, time: '', kind: 'user', text: body.message, images: body.images }); task.status = 'running'; active.add(id); return route.fulfill({ status: 202, json: { started: true } }) }
  if (path.endsWith('/stop')) { active.delete(id); task.status = 'stopped'; return route.fulfill({ json: { stopping: true } }) }
  return route.fulfill({ json: { task, active: active.has(id) } })
 })
 await page.goto('/'); await expect(page.getByRole('heading', { name: 'What would you like to accomplish?' })).toBeVisible()
 await expect(page.getByText('Create flow', { exact: true })).toHaveCount(0)
 await page.getByRole('textbox').fill('Inspect this project and suggest a small improvement')
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 await expect(page.getByRole('radio', { name: 'Web', exact: true })).toBeVisible()
 // 成果清单：展开成果只看交付结果，不展示执行过程和工具原始输出。
 const workspace = page.getByRole('complementary',{name:'Task workspace'}); await expect(workspace).toBeVisible(); await workspace.getByRole('button',{name:'Repository inspected · Done'}).click()
 const detail = workspace.getByRole('region',{name:'Outcome details'}); await expect(detail).toContainText('Mapped the source layout.')
 await expect(page.getByText('Execution steps',{exact:true})).toHaveCount(0); await expect(detail.locator('.process-toggle')).toHaveCount(0); await expect(detail).not.toContainText('Observed source contents')
 await expect.poll(() => page.locator('.assistant-body').first().evaluate(el => el.getBoundingClientRect().width)).toBeGreaterThan(200)
 await page.screenshot({ path: info.outputPath('task-plan-evidence.png') }); await expect(page.getByRole('complementary',{name:'Task workspace'})).toBeVisible()
 await page.getByRole('radio', { name: 'Web', exact: true }).check(); await page.getByRole('button', { name: 'Submit', exact: true }).click()
 await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible(); await page.getByRole('textbox').fill('Editable while working')
 // 执行中有内容时只有插话发送一个按钮；清空后回到停止。
 await expect(page.getByRole('button', { name: 'Send to the running agent', exact: true })).toBeVisible(); await expect(page.getByRole('button', { name: 'Stop', exact: true })).toHaveCount(0)
 await page.getByRole('textbox').fill(''); await page.getByRole('button', { name: 'Stop', exact: true }).click(); await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeVisible()
 await page.reload(); await expect(page.getByText('I inspected the source. Please choose a target.')).toBeVisible()
 await page.getByRole('textbox').fill('Continue with this image'); await page.getByRole('textbox').evaluate(el => { const canvas = document.createElement('canvas'); canvas.width = 2; canvas.height = 2; canvas.toBlob(blob => { const clipboardData = new DataTransfer(); clipboardData.items.add(new File([blob!], 'reference.png', { type: 'image/png' })); el.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, clipboardData })) }) })
 await expect(page.getByRole('button', { name: 'Remove image 1' })).toBeVisible(); await page.getByRole('button', { name: 'Send', exact: true }).click(); await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
 await page.screenshot({ path: info.outputPath('task-chat-resumed.png') })
 if (width < 800) await page.getByRole('button', { name: 'Toggle navigation' }).click()
 await page.getByRole('button', { name: 'New', exact: true }).click(); await expect(page.getByRole('textbox')).toHaveValue(''); await expect(page.getByText('I inspected the source. Please choose a target.')).toHaveCount(0)
 await page.getByRole('textbox').fill('A separate task'); await page.getByRole('button', { name: 'Send', exact: true }).click(); await expect(page.getByRole('radio', { name: 'Web', exact: true })).toBeVisible()
 await page.getByRole('radio', { name: 'Other (write your own)' }).check(); await page.getByRole('textbox', { name: 'Custom answer', exact: true }).fill('A mobile web app'); await page.getByRole('button', { name: 'Submit', exact: true }).click()
 await expect.poll(() => writes.at(-1)).toEqual({ path: '/api/tasks/task-2/questions/q-task-2/answer', body: { answers: { platform: ['A mobile web app'] }, skipped: false } })
 expect(tasks[0].session).not.toBe(tasks[1].session); expect(writes[1]).toEqual({ path: '/api/tasks/task-1/questions/q-task-1/answer', body: { answers: { platform: ['Web'] }, skipped: false } }); expect(writes.find(w => w.body.message === 'Continue with this image')?.body.images).toHaveLength(1); expect(unexpected).toEqual([])
 await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

for (const width of [1440,390]) test(`task management confirmation and active protection ${width}`, async ({page}) => {
 await page.setViewportSize({width,height:900})
 await page.addInitScript(()=>{localStorage.setItem('milo.locale','en');localStorage.setItem('milo.task.selected','manage')})
 let task:any={id:'manage',goal:'Managed task',status:'running',events:[{seq:1,kind:'user',text:'Keep history'}],plan:[]}, active=true, deleted=false
 const actions:string[]=[]
 await page.route('**/api/**', async route=>{
  const path=new URL(route.request().url()).pathname
  if(path.endsWith('/manage') && route.request().method()==='POST') {
   const body=route.request().postDataJSON();actions.push(body.action)
   if(active)return route.fulfill({status:409,json:{error:'Stop execution before managing task'}})
   if(body.action==='delete'){expect(body.name).toBe('Managed task');deleted=true;return route.fulfill({json:{deleted:true}})}
   task={...task,pinned:!task.pinned};return route.fulfill({json:{task,active}})
  }
  if(path.endsWith('/permissions')||path.endsWith('/questions'))return route.fulfill({json:[]})
  return route.fulfill({json:path==='/api/tasks'?(deleted?[]:[task]):{task,active}})
 })
 await page.goto('/');await expect(page.getByRole('region',{name:'Task conversation'}).getByText('Keep history')).toBeVisible()
 // 行内「更多操作」悬停时出现（触屏设备常显）。
 const more=async()=>{await page.locator('.task-list-row',{hasText:'Managed task'}).hover();await page.getByRole('button',{name:'More actions: Managed task'}).click()}
 if(width<800)await page.getByRole('button',{name:'Toggle navigation'}).click()
 await more();await page.getByRole('menuitem',{name:'Delete',exact:true}).click()
 expect(actions).toEqual([]);await page.getByRole('button',{name:'Cancel',exact:true}).click();expect(deleted).toBe(false)
 await more();await page.getByRole('menuitem',{name:'Delete',exact:true}).click()
 await page.getByRole('button',{name:'Delete',exact:true}).click();await expect(page.getByRole('alert')).toContainText('Stop execution');expect(deleted).toBe(false)
 active=false
 await page.getByRole('button',{name:'Delete',exact:true}).click();await expect(page.getByRole('dialog')).toHaveCount(0)
 await expect.poll(()=>page.evaluate(()=>localStorage.getItem('milo.task.selected'))).toBe('')
 expect(deleted).toBe(true)
})
