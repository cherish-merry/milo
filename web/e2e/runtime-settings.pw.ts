import { expect, test } from '@playwright/test'
for (const width of [1440, 390]) test(`runtime settings ${width}`, async ({ page }, info) => {
 await page.setViewportSize({width,height:900})
 await page.addInitScript(()=>{localStorage.setItem('milo.locale','en')})
 let task:any, payload:any
 const runtimes=[{id:'claude-code',name:'Claude Code',installed:true,available:true,task_capable:true},{id:'fake-second',name:'Mock task adapter',installed:true,available:true,task_capable:true},{id:'codex',name:'Codex',installed:true,available:false,task_capable:false,reason:'task_protocol_unsupported'}]
 await page.route('**/api/**',async route=>{
  const path=new URL(route.request().url()).pathname
  if(path==='/api/runtimes')return route.fulfill({json:{default_runtime:'claude-code',runtimes}})
  if(path==='/api/tasks'&&route.request().method()==='GET')return route.fulfill({json:task?[task]:[]})
  if(path==='/api/tasks'&&route.request().method()==='POST'){payload=route.request().postDataJSON();task={id:'mock',runtime:payload.runtime,goal:payload.goal,status:'paused',session:'mock-session',created_at:'',updated_at:'',plan:[],events:[{seq:1,time:'',kind:'user',text:payload.goal}]};return route.fulfill({json:{task,active:false}})}
  if(path==='/api/tasks/mock')return route.fulfill({json:{task,active:false}})
  return route.abort()
 })
 await page.goto('/')
 const input=page.getByRole('textbox');await input.fill('Safe mock task — no real model calls')
 expect((await page.locator('.composer-toolbar').boundingBox())!.y).toBeGreaterThanOrEqual((await page.locator('form.composer').boundingBox())!.y + (await page.locator('form.composer').boundingBox())!.height)
 await page.getByRole('button',{name:'Choose runtime'}).click()
 await expect(page.getByRole('button',{name:/Codex/})).toBeDisabled()
 await page.screenshot({path:info.outputPath(`runtime-picker-${width}.png`),fullPage:true})
 await page.getByRole('button',{name:/Mock task adapter.*Ready/}).click()
 if(width<800)await page.getByRole('button',{name:'Toggle navigation'}).click()
 await page.getByRole('button',{name:'Settings',exact:true}).click()
 await expect(page.locator('.runtime-settings-page')).toBeVisible()
 await expect(page.getByRole('dialog')).toHaveCount(0)
 await page.getByRole('button',{name:'General',exact:true}).click()
 await expect(page.getByText('Interface and response language')).toBeVisible()
 await page.getByRole('button',{name:'Runtime',exact:true}).click()
 await page.getByLabel('Default runtime').selectOption('claude-code')
 await page.screenshot({path:info.outputPath(`runtime-settings-${width}.png`),fullPage:true})
 await page.keyboard.press('Escape');await expect(page.locator('.runtime-settings-page')).toBeHidden()
 if(width<800)await page.getByRole('button',{name:'Toggle navigation',exact:true}).click()
 await expect(input).toHaveValue('Safe mock task — no real model calls')
 await page.getByRole('button',{name:'Send',exact:true}).click()
 await expect(page.locator('.runtime-locked')).toContainText('Mock task adapter')
 expect(payload.runtime).toBe('fake-second')
 await expect(page.getByRole('button',{name:'Choose runtime'})).toHaveCount(0)
 await page.reload();await expect(page.locator('.runtime-locked')).toContainText('Mock task adapter')
 await page.screenshot({path:info.outputPath(`runtime-locked-${width}.png`),fullPage:true})
 if(width>800){const divider=await page.getByRole('separator',{name:'Resize chat and results'}).boundingBox();const left=await page.locator('.task-header').boundingBox();const right=await page.locator('.task-results-heading').boundingBox();expect(divider!.y).toBe(0);expect(left!.y).toBe(right!.y);expect(left!.height).toBe(right!.height)}
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)
})
