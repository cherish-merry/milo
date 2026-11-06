import { useEffect, useRef, useState } from 'react'
import { ApiError, getFlowRevision, listFlowRevisions, restoreFlowRevision, type FlowRevision } from './api'
import { useConfirmation } from './Confirmation'
import { MarkdownContent } from './MarkdownContent'
import { useI18n } from './i18n'
import type { FlowDetail } from './model'
import './flow-history.css'

export function FlowHistory({ flow, dirty, restored, close }: { flow: FlowDetail; dirty: boolean; restored: (flow: FlowDetail) => void; close: () => void }) {
  const { locale } = useI18n(), text = (zh: string, en: string) => locale === 'zh-CN' ? zh : en
  const { confirm, confirmation } = useConfirmation()
  const [revisions, setRevisions] = useState<FlowRevision[]>([])
  const [selected, setSelected] = useState<number | null>(null)
  const [preview, setPreview] = useState<FlowDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [refresh, setRefresh] = useState(0)
  const [latest, setLatest] = useState(flow.revision)
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    return () => { element.close(); if (previous?.isConnected) previous.focus() }
  }, [])
  useEffect(() => {
    let active = true
    setLoading(true); setError(''); setPreview(null)
    listFlowRevisions(flow.id).then(result => {
      if (!active) return
      setRevisions(result.revisions); setLatest(result.latest_revision)
      setSelected(value => result.revisions.some(item => item.revision === value) ? value : result.revisions[0]?.revision ?? null)
    }).catch(() => { if (active) setError(text('无法加载版本历史，请重试。', 'Could not load version history. Please retry.')) }).finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [flow.id, refresh])
  useEffect(() => {
    if (selected === null) return
    let active = true
    setPreview(null); setError('')
    getFlowRevision(flow.id, selected).then(value => { if (active) setPreview(value) }).catch(() => { if (active) setError(text('无法加载此版本，请重试。', 'Could not load this revision. Please retry.')) })
    return () => { active = false }
  }, [flow.id, selected, refresh])
  async function restore() {
    if (!preview || busy) return
    const revision = preview.revision
    const warning = text(`将版本 ${revision} 的完整流程恢复为新版本。已有版本和运行记录不会改变。`, `Restore the complete flow from revision ${revision} as a new revision. Existing versions and runs stay unchanged.`)
    if (!await confirm(warning + (dirty ? text(' 尚未保存的修改将被替换。', ' Your unsaved changes will be replaced.') : ''))) return
    setBusy(true); setError('')
    try { restored(await restoreFlowRevision(flow.id, revision, flow.revision)) }
    catch (error) {
      setError(error instanceof ApiError && error.status === 409
        ? text('流程已有更新版本，未执行恢复；当前草稿保留。请关闭历史并重新打开流程，核对最新版本后再操作。', 'The flow has a newer revision. Nothing was restored and your draft is retained. Close history and reopen the flow to review the latest revision before restoring.')
        : text('恢复失败，当前草稿保留，请重试。', 'Could not restore. Your draft is retained; please retry.'))
    } finally { setBusy(false) }
  }
  return <>{confirmation}<dialog ref={dialog} className="flow-history-dialog" aria-labelledby="flow-history-title" onCancel={event => { event.preventDefault(); if (!busy) close() }} onKeyDown={event => event.stopPropagation()}>
    <header><div><h2 id="flow-history-title">{text('版本历史', 'Version history')}</h2><p>{text('查看已保存的流程，恢复时创建新版本。', 'Inspect saved flows. Restoring creates a new revision.')}</p></div><button type="button" disabled={busy} onClick={close} aria-label={text('关闭版本历史', 'Close version history')}>×</button></header>
    {error && <div className="history-error" role="alert">{error}<button disabled={busy} onClick={() => setRefresh(value => value + 1)}>{text('重新加载', 'Reload')}</button></div>}
    <div className="flow-history-body"><nav aria-label={text('已保存的版本', 'Saved revisions')}>
      {loading ? <p role="status">{text('加载中…', 'Loading…')}</p> : revisions.map(item => <button key={item.revision} type="button" disabled={busy} aria-pressed={selected === item.revision} onClick={() => setSelected(item.revision)}><strong>{text(`版本 ${item.revision}`, `Revision ${item.revision}`)}</strong>{item.revision === latest && <span>{text('最新', 'Latest')}</span>}<small>{item.name}</small></button>)}
    </nav><section className="flow-history-preview" aria-label={text('版本内容', 'Revision contents')}>
      {!preview ? <p>{text('选择版本以查看内容。', 'Select a revision to inspect its contents.')}</p> : <>
        <h3>{preview.name}</h3><MarkdownContent>{preview.description || ''}</MarkdownContent>
        {preview.deliverable_description && <><h4>{text('流程交付', 'Flow deliverables')}</h4><MarkdownContent>{preview.deliverable_description}</MarkdownContent></>}
        {(preview.nodes || []).map(node => <article key={node.id}><h4>{node.title}</h4><MarkdownContent>{node.description || ''}</MarkdownContent>{([['reference_materials', text('参考材料', 'References')], ['deliverable_description', text('交付内容', 'Deliverables')], ['completion_criteria', text('完成标准', 'Completion criteria')]] as const).map(([key, label]) => node[key] ? <div key={key}><h5>{label}</h5><MarkdownContent>{node[key]!}</MarkdownContent></div> : null)}<p className="history-node-policy">{text('执行前人工确认', 'Pre-execution human approval')}: {node.requires_human_approval ? text('明确要求', 'Explicitly required') : text('按风险策略决定', 'Determined by risk policy')} · {text('风险级别', 'Risk')}: {node.risk || 'low'}</p></article>)}
        <p className="history-note">{text('恢复包含节点、连线、布局和完整授权策略；不会修改既有运行的快照。', 'Restores nodes, connections, layout and the complete authorization policy. Existing run snapshots are never modified.')}</p>
      </>}
    </section></div><footer><button type="button" disabled={busy} onClick={close}>{text('关闭', 'Close')}</button><button type="button" className="primary-button" disabled={busy || !preview || preview.revision === latest} onClick={() => void restore()}>{busy ? text('恢复中…', 'Restoring…') : text('恢复为新版本', 'Restore as new revision')}</button></footer>
  </dialog></>
}
