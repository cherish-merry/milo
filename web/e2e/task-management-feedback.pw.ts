import { test, expect } from '@playwright/test'
import type { Task } from '../src/task/model'
for (const width of [1440, 390]) test(`节点结果、忙碌重命名与运行时说明 ${width}`, async ({ page }) => {
 await page.setViewportSize({width,height:1000})
 await page.addInitScript(() => {localStorage.setItem('milo.locale','zh-CN');localStorage.setItem('milo.task.selected','t')})
 const task: Task = {id:'t',runtime:'codex',name:'需求实现',goal:'实现需求',session:'s',status:'running',created_at:'',updated_at:'',events:[],plan:[{id:'review',name:'需求梳理',summary:'需求已确认',status:'reported',evidence:['read']} ]}
 let failRename = true, renames = 0
 const writes: string[] = []
 const errors: string[] = []
 page.on('pageerror', error => errors.push(error.message))
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname
  if (path === '/api/runtimes') return route.fulfill({json:{runtimes:[{id:'claude-code',name:'Claude Code',installed:true,available:true,task_capable:true},{id:'codex',name:'Codex',installed:true,available:false,task_capable:false,reason:'missing_capabilities'}]}})
  if (route.request().method() !== 'GET') writes.push(path)
  if (path.endsWith('/manage')) {
   renames++
   if (failRename) return route.fulfill({status:500,json:{error:'保存失败，请重试'}})
   task.name = route.request().postDataJSON().name
   return route.fulfill({json:{task,active:true}})
  }
  return route.fulfill({json:path === '/api/tasks' ? [task] : path === '/api/debug' ? {debug_prompts:false} : {task,active:true}})
 })
 await page.goto('/')
 await page.locator('[data-node-id="review"]').click()
 const detail = page.locator('.task-node-detail')
 await expect(detail).toContainText('已完成')
 await expect(detail).toContainText('需求已确认')
 await expect(detail).not.toContainText('证据校验')
 await expect(detail).not.toContainText('人工验收')
 await page.screenshot({path:`${process.env.FEEDBACK_SHOTS || 'test-results'}/node-${width}.png`})
 if (width === 390) await page.locator('button[aria-controls="task-list-panel"]').filter({visible:true}).click()
 await page.getByRole('button',{name:'更多操作: 需求实现'}).click()
 await page.getByRole('menuitem',{name:'重命名',exact:true}).click()
 const dialog = page.getByRole('dialog')
 await dialog.getByRole('textbox').fill('加油站上线华语服')
 await dialog.getByRole('button',{name:'重命名',exact:true}).click()
 await expect(dialog.getByRole('alert')).toContainText('保存失败，请重试')
 await expect(dialog.getByRole('textbox')).toHaveValue('加油站上线华语服')
 expect(task.name).toBe('需求实现'); expect(renames).toBe(1)
 await page.screenshot({path:`${process.env.FEEDBACK_SHOTS || 'test-results'}/rename-${width}.png`})
 failRename = false
 await dialog.getByRole('button',{name:'重命名',exact:true}).click()
 await expect(dialog).not.toBeVisible()
 await expect(page.getByRole('button',{name:'更多操作: 加油站上线华语服'})).toBeVisible()
 expect(renames).toBe(2)
 expect(task.status).toBe('running')
 expect(writes).toEqual(['/api/tasks/t/manage', '/api/tasks/t/manage'])
 if (width === 390) await page.locator('#task-list-panel button[aria-controls="task-list-panel"]').click()
 await expect(page.getByRole('button', {name:'停止',exact:true})).toBeEnabled()
 await expect(page.getByText('正在处理任务', {exact:true})).toBeVisible()
 await page.screenshot({path:`${process.env.FEEDBACK_SHOTS || 'test-results'}/rename-success-${width}.png`})
 if (width === 390) await page.locator('button[aria-controls="task-list-panel"]').filter({visible:true}).click()
 expect(errors).toEqual([])
 await page.getByRole('button',{name:'设置',exact:true}).click()
 await expect(page.getByText('CLI 缺少所需能力',{exact:true})).toBeVisible()
 await expect(page.getByRole('option',{name:/Codex/})).toHaveJSProperty('disabled', true)
 await page.screenshot({path:`${process.env.FEEDBACK_SHOTS || 'test-results'}/runtime-${width}.png`})
})
