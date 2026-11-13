import { expect, test } from '@playwright/test'
import type { Task, TaskSnapshot } from '../src/task/model'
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
 await expect(page.getByText('Execution was blocked by tool permissions; no completion claim was accepted.')).toBeVisible()
 const notice = page.locator('.permission-notice')
 await expect(notice).toContainText('Tool not authorized; execution stopped')
 await expect(notice.getByText('Write', { exact: true })).toBeVisible()
 await expect(notice).toContainText('write-1')
 await expect(notice).toContainText('The runtime did not authorize this operation; consult the original error for the reason.')
 await expect(notice).toContainText('The runtime did not return a specific denial reason.')
 await expect(notice).toContainText('No automatic retry or permission-mode changes.')
 await expect(notice).toContainText('This view cannot approve individual tool calls, and messages cannot grant permission.')
 const process = page.getByRole('button', { name: /Activity.*operations/ })
 await expect(process).toHaveAttribute('aria-expanded', 'false')
 await expect(page.locator('.task-activity-summary')).toContainText('Mock diagnostic narration')
 await process.click(); await expect(page.getByText('Mock diagnostic narration')).toBeVisible(); await process.click()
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
 await expect(page.getByText('执行流程将在开始后显示')).toBeVisible()
 await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
 await page.screenshot({ path: info.outputPath('mock-failure-plan-controls.png') })
})

for (const width of [1440, 390]) test(`task-first no-template lifecycle and isolation at ${width}`, async ({ page }, info) => {
 await page.setViewportSize({ width, height: 900 }); await page.addInitScript(() => localStorage.setItem('milo.locale', 'en'))
 const tasks: Task[] = [], writes: { path: string; body: any }[] = [], unexpected: string[] = []; const active = new Set<string>()
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname, method = route.request().method()
  if (path === '/api/runtimes' && method === 'GET') return route.fulfill({ json: { runtimes: [] } })
  if (!path.startsWith('/api/tasks')) { unexpected.push(path); return route.abort() }
  if (path === '/api/tasks' && method === 'GET') return route.fulfill({ json: tasks })
  if (method === 'POST') writes.push({ path, body: route.request().postDataJSON() })
  if (path === '/api/tasks') {
   const body = route.request().postDataJSON(), id = `task-${tasks.length + 1}`
   const task: Task = { id, goal: body.goal, status: 'waiting_input', session: `session-${id}`, created_at: '', updated_at: '', plan: [{ id: 'inspect', status: 'reported', summary: 'Repository inspected', evidence: ['tool-1'] }], events: [{ seq: 1, time: '', kind: 'user', text: body.goal, images: body.images }, { seq: 2, time: '', kind: 'progress', progress: { Kind: 'tool_result', Tool: 'Read', ToolUseID: 'tool-1', Summary: 'Read source', Detail: 'Observed source contents', IsError: false } }, { seq: 3, time: '', kind: 'proposal', text: 'I inspected the source. Please choose a target.', proposal: { text: '', milestones: [], milo_ask: { question: 'Which platform?', reason: 'A target is needed', type: 'select', options: ['Web', 'Desktop'] } } }] }
   tasks.push(task); return route.fulfill({ status: 201, json: { task, active: false } satisfies TaskSnapshot })
  }
  const id = path.split('/')[3], task = tasks.find(t => t.id === id)!
  if (path.endsWith('/messages')) { const body = route.request().postDataJSON(); task.events.push({ seq: task.events.length + 1, time: '', kind: 'user', text: body.message, images: body.images }); task.status = 'running'; active.add(id); return route.fulfill({ status: 202, json: { started: true } }) }
  if (path.endsWith('/stop')) { active.delete(id); task.status = 'stopped'; return route.fulfill({ json: { stopping: true } }) }
  return route.fulfill({ json: { task, active: active.has(id) } })
 })
 await page.goto('/'); await expect(page.getByRole('heading', { name: 'What would you like to accomplish?' })).toBeVisible()
 await expect(page.getByText('Create flow', { exact: true })).toHaveCount(0)
 await page.getByRole('textbox').fill('Inspect this project and suggest a small improvement')
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 await expect(page.getByRole('radio', { name: 'Web', exact: true })).toBeVisible()
 await expect(page.getByRole('complementary',{name:'Task workspace'})).toBeVisible(); await page.locator('[data-node-id="inspect"]').click(); await expect(page.getByRole('heading',{name:'Repository inspected',exact:true})).toBeVisible()
 await expect(page.getByText('Execution steps',{exact:true})).toHaveCount(0); await expect(page.locator('.task-node-detail .process-toggle')).toHaveCount(0); await expect(page.locator('.task-node-detail')).not.toContainText('Observed source contents'); await expect(page.locator('.task-node-detail')).toContainText('Completed')
 await expect.poll(() => page.locator('.assistant-body').first().evaluate(el => el.getBoundingClientRect().width)).toBeGreaterThan(200)
 await page.screenshot({ path: info.outputPath('task-plan-evidence.png') }); await expect(page.getByRole('complementary',{name:'Task workspace'})).toBeVisible()
 await page.getByRole('radio', { name: 'Web', exact: true }).check(); await page.getByRole('button', { name: 'Submit & continue' }).click()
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
 await page.getByRole('radio', { name: 'Other (custom answer)' }).check(); await page.getByRole('textbox', { name: 'Custom answer', exact: true }).fill('A mobile web app'); await page.getByRole('button', { name: 'Submit & continue' }).click(); await expect.poll(() => writes.at(-1)?.body.message).toBe(JSON.stringify({ answer: 'A mobile web app', custom: true }))
 expect(tasks[0].session).not.toBe(tasks[1].session); expect(writes[1].body.message).toBe(JSON.stringify({ answer: 'Web' })); expect(writes.find(w => w.body.message === 'Continue with this image')?.body.images).toHaveLength(1); expect(unexpected).toEqual([])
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
  return route.fulfill({json:path==='/api/tasks'?(deleted?[]:[task]):{task,active}})
 })
 await page.goto('/');await expect(page.getByText('Keep history')).toBeVisible()
 if(width<800)await page.getByRole('button',{name:'Toggle navigation'}).click()
 await page.getByRole('button',{name:'More actions: Managed task'}).click();await page.getByRole('menuitem',{name:'Delete',exact:true}).click()
 expect(actions).toEqual([]);await page.getByRole('button',{name:'Cancel',exact:true}).click();expect(deleted).toBe(false)
 await page.getByRole('button',{name:'More actions: Managed task'}).click();await page.getByRole('menuitem',{name:'Delete',exact:true}).click()
 await page.getByRole('button',{name:'Delete',exact:true}).click();await expect(page.getByRole('alert')).toContainText('Stop execution');expect(deleted).toBe(false)
 active=false
 await page.getByRole('button',{name:'Delete',exact:true}).click();await expect(page.getByRole('dialog')).toHaveCount(0)
 await expect.poll(()=>page.evaluate(()=>localStorage.getItem('milo.task.selected'))).toBe('')
 expect(deleted).toBe(true)
})
