import { expect, test } from '@playwright/test'

test('document preview and downloads preserve quiet conversation without inventing approvals', async ({ page }, info) => {
 await page.addInitScript(() => { localStorage.setItem('milo.locale', 'en'); localStorage.setItem('milo.task.selected', 'documents') })
 const artifacts = ['report.md', 'brief.pdf', 'page.html'].map((name, i) => ({ id: String(i), name, size: 100, sha256: '', evidence_id: 'write', created_at: '' }))
 const task = { id: 'documents', goal: 'Document delivery', status: 'paused', session: 's', created_at: '', updated_at: '', decisions: [], plan: [{ id: 'delivery', title: 'Final delivery', status: 'completed', artifact_ids: artifacts.map(a => a.id), result: { summary: 'Documents delivered.' } }], artifacts, outputs: artifacts.map(artifact => ({ id: `output-${artifact.id}`, node_id: 'delivery', kind: 'file', label: artifact.name, artifact_id: artifact.id, status: 'archived' })), events: [
  { seq: 1, kind: 'proposal', text: 'INTERMEDIATE_CODE', proposal: { text: 'INTERMEDIATE_CODE', milestones: [], continue: true } },
  { seq: 2, kind: 'verification_diagnostic', text: 'RAW_DIAGNOSTIC' },
  { seq: 3, kind: 'proposal', text: 'Your report is available.', proposal: { text: 'Your report is available.', milestones: [], continue: false } },
 ] }
 let previewReads = 0
 await page.route('**/api/**', route => {
  expect(route.request().method()).toBe('GET')
  const url = new URL(route.request().url())
  if (url.pathname.endsWith('/artifacts/1')) return route.fulfill({ body: '%PDF-1.4', contentType: 'application/pdf' })
  if (url.pathname.includes('/artifacts/')) {
   if (!url.searchParams.has('download')) previewReads++
   return route.fulfill({ body: '# Delivery report\n\n**Verified display**\n\n<script>window.artifactExecuted=true</script>', contentType: 'text/plain', headers: url.searchParams.has('download') ? { 'content-disposition': 'attachment; filename="report.md"' } : {} })
  }
  return route.fulfill({ json: url.pathname === '/api/tasks' ? [task] : { task, active: false } })
 })
 await page.goto('/')
 await expect(page.getByText('Your report is available.', { exact: true })).toBeVisible()
 await expect(page.locator('.task-activity-summary')).toHaveCount(0)
 await expect(page.getByRole('region', { name: 'Task conversation' })).not.toContainText('INTERMEDIATE_CODE')
 await expect(page.getByText('Your decision needed', { exact: true })).toHaveCount(0)
 await page.locator('[data-node-id="delivery"]').click()
 await page.getByRole('button', { name: 'Preview · report.md' }).click()
 const dialog = page.getByRole('dialog', { name: 'Preview · report.md' })
 await expect(page.getByRole('heading', { name: 'Delivery report' })).toBeVisible()
 await expect(dialog.getByText('Verified display', { exact: true })).toBeVisible()
 expect(await page.evaluate(() => (window as any).artifactExecuted)).toBeUndefined()
 await expect(dialog).toBeVisible()
 const closeButton = dialog.getByRole('button', { name: 'Close preview · report.md' })
 const closeBox = await closeButton.boundingBox()
 const downloadLink = dialog.getByRole('link', { name: 'Download · report.md' })
 expect((await downloadLink.boundingBox())!.x).toBeLessThan(closeBox!.x)
 const download = page.waitForEvent('download'); await downloadLink.click(); expect((await download).suggestedFilename()).toBe('report.md')
 await page.keyboard.press('Escape'); await expect(dialog).toHaveCount(0)
 await page.getByRole('button', { name: 'Preview · brief.pdf' }).click()
 await expect(page.getByRole('dialog', { name: 'Preview · brief.pdf' }).getByTitle('brief.pdf')).toHaveAttribute('src', /\/api\/tasks\/documents\/artifacts\/1$/)
 await page.locator('.task-artifact-modal-backdrop').click({ position: { x: 4, y: 4 } })
 await expect(page.getByRole('dialog', { name: 'Preview · brief.pdf' })).toHaveCount(0)
 const readsBeforeUnsupported = previewReads
 await page.getByRole('button', { name: 'Preview · page.html' }).click()
 await expect(page.getByText(/cannot be previewed here/)).toBeVisible()
 expect(previewReads).toBe(readsBeforeUnsupported)
 await page.setViewportSize({ width: 390, height: 844 })
 const mobileDialog = page.getByRole('dialog', { name: 'Preview · page.html' })
 const mobileBox = await mobileDialog.boundingBox()
 expect(mobileBox!.width).toBeLessThanOrEqual(390)
 await page.getByRole('button', { name: 'Close preview · page.html' }).click()
 await page.screenshot({ path: info.outputPath('document-results.png'), fullPage: true })
})
