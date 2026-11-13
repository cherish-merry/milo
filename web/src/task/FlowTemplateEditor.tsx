import { useEffect, useMemo, useRef, useState } from 'react'
import { AlertCircle, ArrowLeft, History, Plus, Save, X } from 'lucide-react'
import { ApiError, editFlow } from '../api'
import { useConfirmation } from '../Confirmation'
import { FlowGraph, type GraphNode } from '../FlowGraph'
import { FlowHistory } from '../FlowHistory'
import { MarkdownField, MarkdownPreview } from '../MarkdownField'
import '../flow-editor.css'
import type { FlowDetail, FlowEdge } from '../model'
import { modKey } from '../platform'
import './flow-template.css'

// Flow 只有一种格式：流程（名称、流程目标）+ 节点（名称、一篇 Markdown 文档、执行方、执行前审批）+ 连线（推荐顺序）。
// 流程图是主视图，点节点在右侧侧栏就地编辑；先后关系只在图上维护。
type XY = { x: number; y: number }
type Step = { id: string; title: string; doc: string; dependsOn: string[]; owner: 'agent' | 'user'; approval: boolean }
type Draft = { name: string; description: string; readme: string; steps: Step[]; positions: Record<string, XY> }

function draftOf(flow: FlowDetail): Draft {
  return {
    name: flow.name || '', description: flow.description || '', readme: flow.readme || '',
    steps: (flow.nodes || []).map(node => ({ id: node.id, title: node.title || '', doc: node.description || '',
      dependsOn: node.dependencies || [], owner: node.owner === 'user' ? 'user' : 'agent', approval: !!node.requires_human_approval })),
    positions: { ...(flow.presentation?.node_positions || {}) },
  }
}

// 新节点预填的文档模板：小节都可以删，完成标准和注意事项是可选的。
const docTemplate = (zh: boolean) => zh
  ? '## 目标\n\n\n\n## 交付物\n\n\n\n## 完成标准（可选）\n\n\n\n## 注意事项（可选）\n\n'
  : '## Goal\n\n\n\n## Deliverables\n\n\n\n## Done when (optional)\n\n\n\n## Notes (optional)\n\n'

// 文档里只剩模板标题、没有正文时，视为还没写。
function emptyDoc(doc: string) {
  return !doc.split('\n').some(line => line.trim() && !/^#{1,6}\s/.test(line.trim()))
}

function nextID(used: string[]) {
  for (let index = used.length + 1; ; index++) if (!used.includes(`step-${index}`)) return `step-${index}`
}

export function FlowTemplateEditor({ flow, saved, back, onDirty, zh }: { flow: FlowDetail; saved: (flow: FlowDetail) => void; back: () => void; onDirty: (dirty: boolean) => void; zh: boolean }) {
  const text = (cn: string, en: string) => zh ? cn : en
  const [base, setBase] = useState(flow)
  const [draft, setDraft] = useState(() => draftOf(flow))
  const [busy, setBusy] = useState(false), [error, setError] = useState(''), [message, setMessage] = useState('')
  const [history, setHistory] = useState(false)
  const [selected, setSelected] = useState(''), [selectedEdge, setSelectedEdge] = useState<number | null>(null)
  // 拖到负坐标时存档整体平移；原点随之累加，屏幕上的位置保持不动。
  const [origin, setOrigin] = useState<XY>({ x: 0, y: 0 })
  const originRef = useRef(origin); originRef.current = origin
  const { confirm, confirmation } = useConfirmation()
  const pristine = useMemo(() => JSON.stringify(draftOf(base)), [base])
  const dirty = JSON.stringify(draft) !== pristine
  useEffect(() => { onDirty(dirty); return () => onDirty(false) }, [dirty, onDirty])
  // 撤销 / 重做：每次修改前记下草稿；同一处连续输入或拖动（相同 key）合并成一步。
  const draftRef = useRef(draft); draftRef.current = draft
  const past = useRef<Draft[]>([]), future = useRef<Draft[]>([]), lastKey = useRef('')
  // 撤销后重建文档编辑器，让它显示恢复后的内容。
  const [epoch, setEpoch] = useState(0)
  const update = (patch: Partial<Draft>, key = '') => {
    if (!key || key !== lastKey.current) { past.current.push(draftRef.current); if (past.current.length > 100) past.current.shift() }
    lastKey.current = key; future.current = []
    const next = { ...draftRef.current, ...patch }
    draftRef.current = next; setDraft(next); setMessage('')
  }
  function travel(from: React.MutableRefObject<Draft[]>, to: React.MutableRefObject<Draft[]>) {
    const target = from.current.pop()
    if (!target) return
    to.current.push(draftRef.current); lastKey.current = ''
    draftRef.current = target; setDraft(target); setEpoch(n => n + 1); setMessage(''); setError('')
    if (!target.steps.some(step => step.id === selected)) setSelected('')
    setSelectedEdge(null)
  }
  const ids = draft.steps.map(step => step.id)
  const titles = new Map(draft.steps.map(step => [step.id, step.title || text('未命名节点', 'Untitled node')]))
  const edges: FlowEdge[] = draft.steps.flatMap(step => step.dependsOn.filter(dep => ids.includes(dep) && dep !== step.id).map(dep => ({ source: dep, target: step.id, type: 'success' })))
  const nodes: GraphNode[] = draft.steps.map(step => ({ id: step.id, title: titles.get(step.id)!, description: undefined }))
  // 节点上标出要你处理的节点：人工执行，或执行前需要审批。
  const badges = Object.fromEntries(draft.steps.flatMap(step => step.owner === 'user' ? [[step.id, text('人工', 'Manual')]] : step.approval ? [[step.id, text('需审批', 'Approval')]] : []))
  const index = draft.steps.findIndex(step => step.id === selected)
  const current = index >= 0 ? draft.steps[index] : undefined
  // 是否能沿连线从 from 走到 to；用来拒绝会成环的连线。
  function reaches(from: string, to: string): boolean {
    const seen = new Set<string>(), queue = [from]
    while (queue.length) {
      const id = queue.shift()!
      if (id === to) return true
      if (seen.has(id)) continue
      seen.add(id)
      for (const step of draft.steps) if (step.dependsOn.includes(id)) queue.push(step.id)
    }
    return false
  }
  function setStep(id: string, patch: Partial<Step>, key = '') { update({ steps: draftRef.current.steps.map(step => step.id === id ? { ...step, ...patch } : step) }, key) }
  // 新节点接在当前选中节点之后，位置排在它右边。
  function add() {
    const id = nextID(ids)
    const after = selected && ids.includes(selected) ? [selected] : []
    const anchor = selected ? draft.positions[selected] : undefined
    update({ steps: [...draft.steps, { id, title: '', doc: docTemplate(zh), dependsOn: after, owner: 'agent', approval: false }], positions: { ...draft.positions, [id]: anchor ? { x: anchor.x + 248, y: anchor.y } : { x: 0, y: 0 } } })
    setSelected(id); setSelectedEdge(null)
  }
  // 删除不弹确认：误删可以 ⌘Z 撤销。
  function remove(id: string) {
    if (!draft.steps.some(value => value.id === id)) return
    const positions = { ...draft.positions }
    delete positions[id]
    update({ steps: draft.steps.filter(value => value.id !== id).map(value => ({ ...value, dependsOn: value.dependsOn.filter(dep => dep !== id) })), positions })
    setSelected('')
  }
  function connect(from: string, to: string) {
    if (from === to) return
    if (reaches(to, from)) { setError(text('这条连线会形成循环，没有添加。', 'That link would create a loop, so it was not added.')); return }
    const target = draft.steps.find(step => step.id === to)
    if (target && !target.dependsOn.includes(from)) setStep(to, { dependsOn: [...target.dependsOn, from] })
    setError('')
  }
  function removeEdge() {
    const edge = selectedEdge === null ? undefined : edges[selectedEdge]
    if (!edge) return
    const target = draft.steps.find(step => step.id === edge.target)
    if (target) setStep(target.id, { dependsOn: target.dependsOn.filter(dep => dep !== edge.source) })
    setSelectedEdge(null)
  }
  // 快捷键：选中节点或连线后 Delete / Backspace 删除；⌘Z 撤销，⌘⇧Z 或 ⌘Y 重做。输入框和文档编辑器里保留各自的原生行为。
  const keys = useRef<(event: KeyboardEvent) => void>(() => undefined)
  keys.current = event => {
    if (busy || history || event.defaultPrevented) return
    const target = event.target as HTMLElement | null
    if (target?.closest('input,textarea,select,[contenteditable=true],[role=dialog]')) return
    const mod = event.metaKey || event.ctrlKey, key = event.key.toLowerCase()
    if (mod && key === 'z') { event.preventDefault(); if (event.shiftKey) travel(future, past); else travel(past, future); return }
    if (mod && key === 'y') { event.preventDefault(); travel(future, past); return }
    if (event.key === 'Delete' || event.key === 'Backspace') {
      if (selectedEdge !== null && edges[selectedEdge]) { event.preventDefault(); removeEdge() }
      else if (selected) { event.preventDefault(); remove(selected) }
    }
  }
  useEffect(() => {
    const listener = (event: KeyboardEvent) => keys.current(event)
    document.addEventListener('keydown', listener)
    return () => document.removeEventListener('keydown', listener)
  }, [])
  function problem() {
    if (!draft.name.trim()) return text('请填写流程名称。', 'Name the Flow.')
    if (!draft.description.trim()) return text('请填写流程目标。', 'Add the Flow goal.')
    if (!draft.steps.length) return text('至少添加一个节点。', 'Add at least one node.')
    const missing = draft.steps.find(step => !step.title.trim() || emptyDoc(step.doc))
    if (missing) { setSelected(missing.id); return text('每个节点都要有名称和文档内容。', 'Every node needs a name and some document content.') }
    return ''
  }
  async function save() {
    const issue = problem()
    if (issue) { setError(issue); return }
    setBusy(true); setError(''); setMessage('')
    try {
      const description = draft.description.trim()
      const updated = await editFlow(base.id, {
        base_revision: base.revision, name: draft.name.trim(), description, objective: description, readme: draft.readme.trim(),
        nodes: draft.steps.map(step => ({ id: step.id, title: step.title.trim(), objective: step.doc.trim(), dependencies: step.dependsOn.filter(dep => ids.includes(dep)), owner: step.owner, requires_human_approval: step.owner === 'agent' && step.approval })),
        presentation: { node_positions: draft.positions },
      })
      setBase(updated); setDraft(draftOf(updated)); saved(updated)
      setMessage(text('已保存。', 'Saved.'))
    } catch (e) {
      setError(e instanceof ApiError && e.status === 409 ? text('这个 Flow 已有更新的版本，当前修改仍保留。请返回列表重新打开后再保存。', 'A newer revision exists. Your edits are kept; reopen the Flow before saving.') : (e as Error).message)
    } finally { setBusy(false) }
  }
  return <section className="workspace-page flow-template-editor" aria-label={text('Flow 编辑', 'Edit Flow')}>
    {confirmation}
    {history && <FlowHistory flow={base} dirty={dirty} close={() => setHistory(false)} restored={updated => { past.current = []; future.current = []; setBase(updated); setDraft(draftOf(updated)); saved(updated); setHistory(false); setSelected(''); setMessage(text('已恢复到所选版本。', 'Restored the selected revision.')) }} />}
    <header className="editor-toolbar">
      <button className="back-button" aria-label={text('返回 Flow 库', 'Back to Flow library')} title={text('返回 Flow 库', 'Back to Flow library')} disabled={busy} onClick={async () => { if (!dirty || await confirm(text('放弃尚未保存的修改？', 'Discard unsaved changes?'))) back() }}><ArrowLeft size={15} /></button>
      <div><h1>{draft.name || base.id}</h1>{dirty && <small>{text('有未保存的修改', 'Unsaved changes')}</small>}</div>
      <div className="editor-actions">
        <button type="button" disabled={busy} onClick={add}><Plus size={15} />{text('节点', 'Node')}</button>
        <button type="button" disabled={busy} onClick={() => setHistory(true)}><History size={15} />{text('历史', 'History')}</button>
        <button type="button" className="primary-button" disabled={busy || !dirty} onClick={() => void save()}><Save size={15} />{busy ? text('保存中…', 'Saving…') : text('保存', 'Save')}</button>
      </div>
    </header>

    <div className="flow-template-workbench">
      <div className="flow-template-stage">
        <div className="flow-template-banners" role="status" aria-live="polite">
          {error && <p className="flow-template-error" role="alert"><AlertCircle size={14} aria-hidden />{error}</p>}
          {message && <p className="flow-template-message">{message}</p>}
        </div>
        {nodes.length > 0
          ? <FlowGraph worldOrigin={origin} nodes={nodes} edges={edges} editable readableFit focusMode openOnClick disabled={busy} showKey={false}
              nodeBadges={badges} selectedId={selected || undefined} onSelect={id => { setSelected(id); setSelectedEdge(null) }} onInspect={id => { setSelected(id); setSelectedEdge(null) }}
              selectedEdge={selectedEdge} onSelectEdge={edge => { setSelectedEdge(edge); setSelected('') }} onDeleteEdge={removeEdge}
              onDeleteNode={() => { if (selected) remove(selected) }} onConnect={connect} nodePositions={draft.positions}
              onMove={(id, x, y, normalized, shift) => {
                if (busy) return
                if (shift) setOrigin({ x: originRef.current.x + shift.x, y: originRef.current.y + shift.y })
                update({ positions: normalized || { ...draftRef.current.positions, [id]: { x, y } } }, `move:${id}`)
              }} />
          : <div className="flow-template-empty">
              <h2>{text('还没有节点', 'No nodes yet')}</h2>
              <p>{text('添加节点，按模板写清目标和交付物，再用连线排出先后。', 'Add nodes, fill in the goal and deliverables from the template, then link them in order.')}</p>
              <div><button type="button" className="primary-button" onClick={add}><Plus size={15} />{text('添加节点', 'Add node')}</button></div>
            </div>}
      </div>

      <aside className="flow-template-panel" aria-label={current ? text('节点', 'Node') : text('流程', 'Flow')}>
        {current
          ? <>
              <header className="flow-panel-head">
                <button type="button" className="flow-panel-back" onClick={() => setSelected('')}><ArrowLeft size={14} />{text('流程', 'Flow')}</button>
              </header>
              <label>{text('节点名称', 'Node name')}<input key={`title-${current.id}`} autoFocus={!current.title} placeholder={text('例如：技术方案', 'e.g. Technical design')} value={current.title} disabled={busy} maxLength={80} aria-invalid={!!error && !current.title.trim()} onChange={event => setStep(current.id, { title: event.target.value }, `title:${current.id}`)} /></label>
              <div className="flow-panel-doc"><MarkdownField key={`doc-${current.id}-${epoch}`} label={text('节点文档', 'Node document')} value={current.doc} disabled={busy} aria-invalid={!!error && emptyDoc(current.doc)} placeholder={text('写清这个节点的目标、交付物，可选完成标准和注意事项', 'Goal, deliverables, and optionally done-when and notes')} onChange={value => setStep(current.id, { doc: value }, `doc:${current.id}`)} /></div>
              <fieldset className="flow-panel-choice" disabled={busy}>
                <legend>{text('执行方', 'Executor')}</legend>
                <div className="flow-panel-segment">
                  <label><input type="radio" name={`owner-${current.id}`} checked={current.owner === 'agent'} onChange={() => setStep(current.id, { owner: 'agent' })} />Agent</label>
                  <label><input type="radio" name={`owner-${current.id}`} checked={current.owner === 'user'} onChange={() => setStep(current.id, { owner: 'user' })} />{text('人工', 'Manual')}</label>
                </div>
                <small>{current.owner === 'user' ? text('轮到该节点时任务暂停，人工完成后点「我已完成」继续。', 'The task pauses here; continue by marking it done.') : text('由 Agent 执行。', 'The agent runs this step.')}</small>
              </fieldset>
              {current.owner === 'agent' && <label className="flow-panel-check"><input type="checkbox" role="switch" aria-checked={current.approval} className="flow-panel-switch" checked={current.approval} disabled={busy} onChange={event => setStep(current.id, { approval: event.target.checked })} /><span>{text('执行前审批', 'Approval before running')}<small>{text('适用于合并、部署、发布等节点：轮到时先请求审批，拒绝则跳过。', 'For merges, deploys or releases: approve first, or skip.')}</small></span></label>}
            </>
          : <>
              <header className="flow-panel-head"><h2>{text('流程', 'Flow')}</h2></header>
              <label>{text('名称', 'Name')}<input value={draft.name} disabled={busy} maxLength={80} aria-invalid={!!error && !draft.name.trim()} onChange={event => update({ name: event.target.value }, 'name')} /></label>
              <label>{text('流程目标', 'Flow goal')}<textarea rows={4} value={draft.description} disabled={busy} placeholder={text('例如：把已评审的服务端需求推进到可提测', 'e.g. Take a reviewed server request to ready-for-testing')} aria-invalid={!!error && !draft.description.trim()} onChange={event => update({ description: event.target.value }, 'description')} /></label>
              <div className="flow-panel-doc"><MarkdownField key={`readme-${epoch}`} label={text('使用说明', 'Usage notes')} value={draft.readme} disabled={busy} placeholder={text('适用场景、注意事项；可以写“依赖”小节列出推荐的技能或工具（只是声明，不强制）', 'When to use it and notes; add a “Dependencies” section for recommended skills or tools (declarative only)')} onChange={value => update({ readme: value }, 'readme')} /></div>
              <p className="flow-panel-tip">{text(`点击节点编辑文档；悬停节点后从边缘圆点拖到另一节点即可连线。选中节点或连线按 Delete 删除，${modKey}Z 撤销。`, `Click a node to edit its document; drag from a node’s edge dot to link it. Press Delete to remove the selected node or link, ${modKey}Z to undo.`)}</p>
            </>}
      </aside>
    </div>
  </section>
}

// 只读预览（MiloHub）：流程目标 + 节点文档。
export function FlowTemplatePreview({ flow, zh }: { flow: FlowDetail; zh: boolean }) {
  const text = (cn: string, en: string) => zh ? cn : en
  return <div className="flow-template-body is-preview">
    {flow.description && <section className="flow-template-section"><h2>{text('流程目标', 'Flow goal')}</h2><MarkdownPreview>{flow.description}</MarkdownPreview></section>}
    <section className="flow-template-section"><h2>{text('节点', 'Nodes')}</h2>{flow.nodes?.length ? <ul className="flow-template-list">{flow.nodes.map(node => <li key={node.id}><b>{node.title || node.id}{node.owner === 'user' && <em>{text('人工', 'Manual')}</em>}{node.requires_human_approval && <em>{text('需审批', 'Approval')}</em>}</b>{node.description && <MarkdownPreview>{node.description}</MarkdownPreview>}</li>)}</ul> : <p className="muted">{text('无', 'None')}</p>}</section>
  </div>
}
