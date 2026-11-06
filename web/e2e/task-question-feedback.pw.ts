import { test, expect } from '@playwright/test'
import type { Task } from '../src/task/model'
for (const width of [1440, 390]) test(`推荐问题逐题回答 ${width}`, async ({ page }) => {
 await page.setViewportSize({ width, height: 1000 })
 await page.addInitScript(() => { localStorage.setItem('milo.locale', 'zh-CN'); localStorage.setItem('milo.task.selected', 't') })
 const task: Task = { id:'t', goal:'小游戏', session:'s', status:'waiting_input', created_at:'', updated_at:'', plan:[], events:[], decisions:[
  { id:'q1', session:'s', question:{ question:'在哪个平台运行？', reason:'确定交付目标', type:'select', options:['浏览器','桌面'], recommended:['浏览器'], recommendation_reason:'便于分享' } },
  { id:'q2', session:'s', question:{ question:'使用什么操作方式？', reason:'确定输入设计', type:'multiselect', options:['键盘','触屏'], recommended:['键盘'] } },
 ] }
 const submitted: unknown[] = []
 await page.route('**/api/**', async route => {
  const path = new URL(route.request().url()).pathname
  if (route.request().method() === 'POST') {
   const value = JSON.parse(route.request().postDataJSON().message)
   submitted.push(value)
   task.decisions!.find(d => d.id === value.decision_answer.id)!.answer = value.decision_answer.value
   // 回答后撤下旧候选，模拟文件同步后的重新评估，不直接继续旧问题队列。
   if (value.decision_answer.id === 'q1') task.decisions![1] = { ...task.decisions![1], id:'q2-reassessed' }
   return route.fulfill({ json:{ started:true } })
  }
  return route.fulfill({ json:path === '/api/tasks' ? [task] : { task, active:false } })
 })
 await page.goto('/')
 const option = page.getByRole('radio', { name:/浏览器.*建议/ })
 await expect(option).toBeVisible(); await expect(option).not.toBeChecked()
 await expect(page.getByText('使用什么操作方式？')).toHaveCount(0)
 await expect(page.getByRole('heading',{name:'执行流程',exact:true})).toHaveCount(1)
 await expect(page.getByText('实际执行计划',{exact:true})).toHaveCount(0)
 await option.click(); expect(submitted).toHaveLength(0)
 await page.getByRole('button',{name:/提交/}).click()
 await expect(page.getByRole('checkbox',{name:/键盘.*建议/})).toBeVisible()
 await expect(page.getByRole('checkbox',{name:/键盘.*建议/})).not.toBeChecked()
 await page.getByRole('radio',{name:'其他（自定义回答）'}).click()
 await page.getByRole('textbox',{name:'自定义回答'}).fill('手柄')
 await page.getByRole('button',{name:/提交/}).click()
 await expect.poll(() => submitted).toEqual([
  {decision_answer:{id:'q1',session:'s',value:{answer:'浏览器'}}},
  {decision_answer:{id:'q2-reassessed',session:'s',value:{answer:['手柄'],custom:true}}},
 ])
})
