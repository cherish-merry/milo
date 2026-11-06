import { expect, test } from '@playwright/test'
import reference from './task-graph-fixture.json' with { type: 'json' }
import type { Task } from '../src/task/model'
for (const width of [1440,1100,390]) test(`resizable historical graph and live polling ${width}`, async ({page}, info) => {
 await page.setViewportSize({width,height:900})
 await page.addInitScript(()=>{localStorage.setItem('milo.locale','en');localStorage.setItem('milo.task.selected','historical')})
 const task: Task = {id:'historical',goal:'实现贪吃蛇 · historical mock',status:'failed',session:'retained',created_at:'',updated_at:'',events:[{seq:1,time:'',kind:'user',text:'实现贪吃蛇'}],plan:[],flow_reference:{flow_id:reference.flow_id,name:reference.name,version:'6',guidance:JSON.stringify({outcomes:reference.nodes})},artifacts:[{id:'snake',name:'deliverables/snake.html',size:8527,sha256:'mock',created_at:'',evidence_id:'write'}]}
 const original=JSON.stringify(task)
 let live=false, requests=0
 await page.route('**/api/**',route=>{
  expect(route.request().method()).toBe('GET'); requests++
  const path=new URL(route.request().url()).pathname
  if(path.endsWith('/artifacts/snake'))return route.fulfill({body:'<h1>Mock snake result</h1>',contentType:'text/plain'})
  const current=live?{...task,flow_reference:reference,status:'running',plan:[{id:'coding',reference_node_id:'ai-coding',status:'in_progress',summary:'Mock implementation in progress',evidence:[],artifact_ids:['snake']}]}:task
  return route.fulfill({json:path==='/api/tasks'?[current]:{task:current,active:live,resolved_reference:live?undefined:reference}})
 })
 await page.goto('/'); await page.getByRole('textbox').fill('Preserve shared draft')
 await expect(page.getByRole('button',{name:'Task workspace'})).toHaveCount(0)
 await expect(page.locator('[data-node-id]')).toHaveCount(0)
 await expect(page.getByText('The workflow will appear when work begins')).toBeVisible()
 await expect(page.locator('.graph-route,.stage-state')).toHaveCount(0)
 await page.getByRole('button',{name:'Preview · deliverables/snake.html',exact:true}).click()
 await expect(page.getByText(/Preview unavailable for this format/)).toBeVisible()
 await page.screenshot({path:info.outputPath(`results-${width}.png`)})
 await expect(page.getByRole('button',{name:'Fullscreen',exact:true})).toHaveCount(0)
 const divider=page.getByRole('separator',{name:'Resize chat and results'})
 if(width>800){
  await divider.focus();await page.keyboard.press('Home');await expect(divider).toHaveAttribute('aria-valuenow','30')
  await page.keyboard.press('End');await expect(divider).toHaveAttribute('aria-valuenow','70')
  await page.keyboard.press('ArrowRight');await expect(divider).toHaveAttribute('aria-valuenow','70')
  const box=(await divider.boundingBox())!, work=(await page.locator('.task-workspace').boundingBox())!
  await page.mouse.move(box.x+4,box.y+50);await page.mouse.down();await page.mouse.move(work.x+work.width*.5,box.y+50);await page.mouse.up()
  expect(Number(await divider.getAttribute('aria-valuenow'))).toBeGreaterThan(45)
  expect(Number(await divider.getAttribute('aria-valuenow'))).toBeLessThan(55)
 } else await expect(divider).toBeHidden()
 live=true
 await expect(page.locator('[data-node-id="coding"]')).toBeVisible({timeout:10000})
 await page.getByRole('button',{name:'Fit canvas',exact:true}).click()
 await page.screenshot({path:info.outputPath(`resized-${width}.png`)})
 await page.getByRole('button',{name:'Reset',exact:true}).click()
 await page.locator('[data-node-id="coding"]').focus(); await page.keyboard.press('Enter')
 const svg=page.locator('.task-progress-canvas svg'); const before=await svg.getAttribute('style')
 await expect(page.locator('.task-node-detail strong')).toHaveText('In progress',{timeout:10000})
 await expect(page.locator('.task-node-detail').getByText('Execution steps',{exact:true})).toHaveCount(0)
 await expect(page.locator('.task-node-detail .process-toggle')).toHaveCount(0)
 await expect(page.locator('.task-node-detail')).toContainText('Mock implementation in progress')
 await expect(page.locator('[data-node-id="coding"]')).toHaveAttribute('aria-pressed','true')
 await expect(svg).toHaveAttribute('style',before!)
 await page.getByRole('button',{name:'Preview · deliverables/snake.html',exact:true}).last().click()
 await expect(page.locator('.task-node-detail')).toContainText('Preview unavailable for this format')
 await page.screenshot({path:info.outputPath(`live-resized-${width}.png`)})
 await expect(page.getByRole('button',{name:'Back to chat',exact:true})).toHaveCount(0)
 await expect(page.getByRole('textbox')).toHaveValue('Preserve shared draft')
 expect(JSON.stringify(task)).toBe(original);expect(requests).toBeGreaterThan(4)
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)
})

test('missing historical revision shows descriptions only, no fabricated links or state',async({page})=>{
 await page.addInitScript(()=>{localStorage.setItem('milo.locale','en');localStorage.setItem('milo.task.selected','missing')})
 const task={id:'missing',goal:'Missing pinned revision',status:'failed',events:[],plan:[],flow_reference:{flow_id:reference.flow_id,name:reference.name,version:'99',guidance:JSON.stringify({outcomes:reference.nodes})}}
 await page.route('**/api/**',route=>route.fulfill({json:new URL(route.request().url()).pathname==='/api/tasks'?[task]:{task,active:false,resolved_reference:null}}))
 await page.goto('/');await expect(page.getByRole('button',{name:'Task workspace'})).toHaveCount(0)
 await expect(page.getByText('The workflow will appear when work begins')).toBeVisible()
 await expect(page.locator('[data-node-id]')).toHaveCount(0)
 await expect(page.locator('.graph-route,.stage-state')).toHaveCount(0)
})
