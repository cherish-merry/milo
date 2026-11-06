import { test, expect } from '@playwright/test'
import type { Task } from '../src/task/model'
for (const width of [1440,390]) test(`Markdown outcomes and scoped pending confirmation ${width}`, async ({page}, info) => {
 await page.setViewportSize({width,height:1000})
 await page.addInitScript(()=>{localStorage.setItem('milo.locale','en');localStorage.setItem('milo.task.selected','decision')})
 const task: Task={id:'decision',goal:'Mock scoped delivery',status:'waiting_input',session:'stable',created_at:'',updated_at:'',events:[],plan:[],decisions:[{id:'decision:q1',session:'stable',question:{question:'Configuration only or new functionality?',reason:'Scope must be confirmed before dependent implementation.',type:'textarea',options:[]}}],artifacts:[{id:'a',name:'review.md',sha256:'hidden-hash',size:100,evidence_id:'write1',created_at:''}]}
 let fail=true, submitted:any
 await page.route('**/api/**',async route=>{
 const path=new URL(route.request().url()).pathname
 if(route.request().method()==='POST'){expect(path).toBe('/api/tasks/decision/messages');submitted=JSON.parse(route.request().postDataJSON().message);return route.fulfill({json:{started:true}})}
 if(path.endsWith('/artifacts/a')){if(fail)return route.fulfill({status:404});return route.fulfill({contentType:'text/plain',body:'# Review draft\n\n| Area | Outcome |\n| --- | --- |\n| Scope | Pending |\n\n```ts\nconst draft = true\n```\n\n[Reference](https://example.com)\n\n<script>window.executed=true</script>\n\n[unsafe](javascript:alert(1))'})}
 return route.fulfill({json:path==='/api/tasks'?[task]:{task,active:false}})
 })
 await page.goto('/');await expect(page.getByRole('textbox',{name:'Configuration only or new functionality?'})).toBeVisible()
 await expect(page.getByRole('complementary',{name:'Task workspace'})).toBeVisible()
 await page.getByRole('button',{name:'Preview · review.md'}).click();await expect(page.getByRole('alert')).toBeVisible();fail=false;await page.getByRole('button',{name:'Retry',exact:true}).click()
 await expect(page.getByRole('heading',{name:'Review draft'})).toBeVisible();await expect(page.getByRole('table')).toBeVisible();await expect(page.locator('.task-artifact-preview pre code')).toHaveText('const draft = true\n')
 await expect(page.getByRole('link',{name:'Reference',exact:true})).toHaveAttribute('href','https://example.com')
 expect(await page.evaluate(()=>(window as any).executed)).toBeUndefined();await expect(page.locator('.task-artifacts script')).toHaveCount(0)
 await expect(page.locator('.task-artifacts')).not.toContainText('hidden-hash');await expect(page.getByRole('link',{name:/Download/})).toBeVisible()
 await page.screenshot({path:info.outputPath(`markdown-decisions-${width}.png`),fullPage:true})
 await expect(page.getByRole('region',{name:'Pending decisions',exact:true})).toHaveCount(0);await expect(page.getByRole('button',{name:'Task workspace'})).toHaveCount(0)
 await page.getByRole('textbox',{name:'Configuration only or new functionality?'}).fill('Configuration only, draft first')
 await page.screenshot({path:info.outputPath(`shared-action-card-${width}.png`),fullPage:true})
 await page.getByRole('button',{name:'Submit & continue',exact:true}).click();await expect.poll(()=>submitted).toEqual({decision_answer:{id:'decision:q1',session:'stable',value:{answer:'Configuration only, draft first'}}})
})
