import { expect, test } from '@playwright/test'
import fs from 'node:fs'
for (const width of [1440, 390]) test(`显式交付端到端 ${width}`, async ({ page }, info) => {
 const fixturePath = process.env.MILO_OUTPUT_FIXTURE
 test.skip(!fixturePath, '需先由 Go API 集成测试导出离线真实归档 fixture')
 const { snapshot, content } = JSON.parse(fs.readFileSync(fixturePath!, 'utf8'))
 const task = snapshot.task
 await page.setViewportSize({width, height:1100})
 await page.addInitScript(id => { localStorage.setItem('milo.locale','zh-CN'); localStorage.setItem('milo.task.selected',id) }, task.id)
 await page.route('**/api/**', route => {
  expect(route.request().method()).toBe('GET')
  const path = new URL(route.request().url()).pathname
  if(path.includes('/artifacts/')) return route.fulfill({body:content,contentType:'text/plain',headers:{'Content-Disposition':'attachment; filename="config.md"'}})
  return route.fulfill({json:path === '/api/tasks' ? [task] : path === '/api/runtimes' ? {runtimes:[]} : path.endsWith('/permissions') ? [] : snapshot})
 })
 await page.goto('/')
 await page.locator('[data-node-id="review"]').click()
 const detail=page.locator('.task-node-detail')
 await expect(detail).toContainText('需求评审文档')
 await expect(detail).toContainText('尚无关联的已归档文件')
 await expect(detail.getByRole('link')).toHaveCount(0)
 await page.screenshot({path:info.outputPath(`outputs-missing-${width}.png`),fullPage:true})
 await page.locator('[data-node-id="config"]').click()
 await expect(detail).toContainText('需求配置文档')
 await expect(detail.getByRole('link',{name:'下载已归档文件'})).toHaveAttribute('href',new RegExp(`/api/tasks/${task.id}/artifacts/`))
 await detail.getByRole('button',{name:'预览 · config.md'}).click()
 await expect(detail).toContainText('离线生成的真实文件。')
 const href = await detail.getByRole('link',{name:'下载已归档文件'}).getAttribute('href')
 expect(href).toContain('?download=1')
 expect(await page.evaluate(async url => (await fetch(url!)).text(), href)).toBe(content)
 await page.screenshot({path:info.outputPath(`outputs-node-${width}.png`),fullPage:true})
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)
})
