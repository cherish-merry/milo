import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { ArrowLeft, Download, FileDown, MoreHorizontal, Plus, Search, Share2, Trash2, Upload, Workflow } from 'lucide-react'
import { createFlow, deleteInstalledFlowHub, exportFlow, getFlow, getFlowHub, importFlow, installFlowHub, listFlowHub, listFlows, publishFlowHub, type FlowHubSummary } from '../api'
import { useConfirmation } from '../Confirmation'
import type { FlowDetail, FlowSummary } from '../model'
import { FlowTemplateEditor, FlowTemplatePreview } from './FlowTemplateEditor'
import { friendlyFlowHubError } from './flowhubErrors'

export function FlowLibrary({ zh, onDirty = ignoreDirty, initialFlow }: { zh: boolean; onDirty?: (dirty: boolean) => void; initialFlow?: string }) {
  const [flows, setFlows] = useState<FlowSummary[]>([]), [selected, setSelected] = useState(initialFlow || ''), [detail, setDetail] = useState<FlowDetail>()
  const [remote, setRemote] = useState<FlowHubSummary>(), [remoteDetail, setRemoteDetail] = useState<FlowDetail>()
  const [error, setError] = useState(''), [loading, setLoading] = useState(true), [retry, setRetry] = useState(0)
  const [source, setSource] = useState<'local' | 'hub'>('local'), [hubFlows, setHubFlows] = useState<FlowHubSummary[]>([]), [query, setQuery] = useState('')
  const [publishing, setPublishing] = useState<FlowSummary>(), [busy, setBusy] = useState(false), [notice, setNotice] = useState('')
  const [creating, setCreating] = useState(false)
  const { confirm, confirmation } = useConfirmation()
  useEffect(() => {
    let current = true
    setLoading(true); setError(''); setDetail(undefined); setRemoteDetail(undefined)
    const request = selected ? getFlow(selected) : remote ? getFlowHub(remote.namespace, remote.name, remote.version) : source === 'local' ? listFlows() : listFlowHub(query)
    void request.then(value => {
      if (!current) return
      if (!Array.isArray(value)) remote ? setRemoteDetail(value) : setDetail(value)
      else if (source === 'local') setFlows(value as FlowSummary[])
      else setHubFlows(value as FlowHubSummary[])
    }).catch(e => { if (current) setError((e as Error).message) }).finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [selected, remote, retry, source, query])
  async function install(item: FlowHubSummary) {
    setBusy(true); setError(''); setNotice('')
    try { const existed = hasLocalPackage(flows, item); const flow = await installFlowHub(item.namespace, item.name, item.version); setFlows(await listFlows()); setRemote(undefined); setSource('local'); setSelected(flow.id); setNotice(existed ? (zh ? '已更新本地 Flow。' : 'Updated the local Flow.') : (zh ? '已下载到本地 Flow 库。' : 'Downloaded to the local Flow library.')) }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  async function remove(flow: FlowSummary) {
    const name = flow.name || flow.id
    if (!await confirm(zh ? `从本地删除“${name}”？FlowHub 上的版本不会受影响。` : `Delete “${name}” locally? The FlowHub package will not be affected.`)) return
    setBusy(true); setError('')
    try { await deleteInstalledFlowHub(flow.id, name); setFlows(items => items.filter(item => item.id !== flow.id)); setNotice(zh ? '已删除本地副本。' : 'Local copy deleted.') }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  // 新建、导入都把新 Flow 直接交给编辑器；导出产生可再次导入的文件。
  async function create(input: { name: string; description: string }) {
    setBusy(true); setError(''); setNotice('')
    try { const flow = await createFlow(input); setFlows(await listFlows()); setCreating(false); setSelected(flow.id); setNotice(zh ? '已创建 Flow，继续添加节点并用连线排出先后。' : 'Flow created. Add its nodes and link them in order.') }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  async function importFile(file: File) {
    setBusy(true); setError(''); setNotice('')
    try {
      const content = await file.text()
      try { JSON.parse(content) } catch { throw new Error(zh ? '该文件不是有效的 JSON Flow 文件。' : 'That file is not a valid JSON Flow document.') }
      const flow = await importFlow(content)
      setFlows(await listFlows()); setSelected(flow.id); setNotice(zh ? `已导入“${flow.name || flow.id}”。` : `Imported “${flow.name || flow.id}”.`)
    } catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  async function download(flow: FlowSummary) {
    setBusy(true); setError(''); setNotice('')
    try { saveJSONFile(await exportFlow(flow.id), flowFileName(flow)); setNotice(zh ? '已导出 Flow 文件。' : 'Flow file exported.') }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  const previewing = !!remoteDetail && !!remote
  return <section className={`task-flow-library ${(detail || previewing) && !loading && !error ? 'task-flow-board' : ''}`} aria-label={zh ? 'Flow 库' : 'Flow library'}>
    {confirmation}
    {!detail && !previewing && <div className="flow-library-intro"><header className="is-list"><div className="flow-source-tabs"><button className={source === 'local' ? 'active' : ''} onClick={() => setSource('local')}>{zh ? '本地' : 'Local'}</button><button className={source === 'hub' ? 'active' : ''} onClick={() => setSource('hub')}>FlowHub</button></div>{source === 'local' && <div className="flow-library-actions"><button disabled={busy} onClick={() => { setCreating(true); setNotice('') }}><Plus size={15}/>{zh ? '新建 Flow' : 'New Flow'}</button><label className="flow-import-action"><Upload size={15}/>{zh ? '导入 Flow' : 'Import Flow'}<input type="file" accept="application/json,.json" disabled={busy} onChange={event => { const file = event.target.files?.[0]; event.target.value = ''; if (file) void importFile(file) }}/></label></div>}</header></div>}
    {notice && <p className="flow-hub-notice" role="status">{notice}</p>}
    {!selected && !remote && source === 'hub' && <label className="flow-hub-search"><Search size={16}/><input value={query} onChange={event => setQuery(event.target.value)} placeholder={zh ? '搜索 Flow' : 'Search Flows'}/></label>}
    {(loading ? <p role="status">{zh ? '正在加载…' : 'Loading…'}</p> : error ? <div className="flow-library-error" role="alert"><p>{friendlyFlowError(error, zh)}</p>{friendlyFlowError(error, zh) !== error && <details><summary>{zh ? '详细信息' : 'Details'}</summary><code>{error}</code></details>}<div><button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button>{(selected || remote) && <button onClick={() => { setSelected(''); setRemote(undefined) }}>{zh ? '返回列表' : 'Back to library'}</button>}</div></div> : detail ? <FlowTemplateEditor key={detail.id} flow={detail} saved={setDetail} back={() => { setSelected(''); void listFlows().then(setFlows).catch(() => undefined) }} onDirty={onDirty} zh={zh} /> : previewing ? <FlowHubPreview flow={remoteDetail} item={remote} local={hasLocalPackage(flows, remote)} zh={zh} busy={busy} back={() => setRemote(undefined)} install={install}/> : source === 'local' ? <LocalFlows flows={flows} zh={zh} busy={busy} open={setSelected} publish={setPublishing} remove={remove} download={download}/> : <HubFlows flows={hubFlows} local={flows} zh={zh} busy={busy} open={setRemote} install={install}/>) }
    {creating && <CreateFlow zh={zh} busy={busy} close={() => setCreating(false)} submit={create}/>}
    {publishing && (<PublishFlow flow={publishing} zh={zh} busy={busy} close={() => setPublishing(undefined)} submit={async input => {
      setBusy(true); setError('')
      try { const updated = await publishFlowHub(input); setFlows(items => items.map(item => item.id === updated.id ? updated : item)); setPublishing(undefined); setNotice(zh ? 'Flow 已发布并关联到 FlowHub。' : 'Flow published and linked to FlowHub.') }
      catch (e) { setError((e as Error).message) } finally { setBusy(false) }
    }}/>)}
  </section>
}

function LocalFlows({ flows, zh, busy, open, publish, remove, download }: { flows: FlowSummary[]; zh: boolean; busy: boolean; open: (id: string) => void; publish: (flow: FlowSummary) => void; remove: (flow: FlowSummary) => Promise<void>; download: (flow: FlowSummary) => Promise<void> }) {
  if (!flows.length) return <p>{zh ? '暂无 Flow。你仍可直接创建任务。' : 'No Flows yet. You can still start a task directly.'}</p>
  return <div className="task-flow-grid">{flows.map(flow => {
    const name = flow.name || flow.id, chain = stageChain(flow)
    // 卡片回答“流程目标、经过哪些节点”；版本和数量留给编辑页的历史。
    return <article className="flow-library-card flow-local-card" key={flow.id}>
      <button className="flow-card-main" onClick={() => open(flow.id)} aria-label={`${zh ? '编辑 Flow' : 'Edit Flow'} · ${name}`}>
        <Workflow size={22}/><h3>{name}</h3>
        <p className="flow-card-summary">{flowSummaryText(flow.description || '') || (zh ? '还没有写流程目标。' : 'No description yet.')}</p>
        <p className={`flow-card-chain ${chain ? '' : 'is-empty'}`}>{chain || (zh ? '还没有节点' : 'No nodes yet')}</p>
      </button>
      <FlowCardMenu name={name} zh={zh} busy={busy} actions={[[{ label: zh ? '发布到 FlowHub' : 'Publish to FlowHub', icon: <Share2 size={15}/>, run: () => publish(flow) }, { label: zh ? '导出文件' : 'Export file', icon: <FileDown size={15}/>, run: () => void download(flow) }], [{ label: zh ? '删除' : 'Delete', icon: <Trash2 size={15}/>, danger: true, run: () => void remove(flow) }]]}/>
    </article>
  })}</div>
}

function HubFlows({ flows, local, zh, busy, open, install }: { flows: FlowHubSummary[]; local: FlowSummary[]; zh: boolean; busy: boolean; open: (flow: FlowHubSummary) => void; install: (flow: FlowHubSummary) => Promise<void> }) {
  if (!flows.length) return <p>{zh ? 'FlowHub 暂无匹配内容。' : 'No matching Flows in FlowHub.'}</p>
  return <div className="task-flow-grid">{flows.map(flow => { const update = hasLocalPackage(local, flow); return <article className="flow-library-card flow-hub-card" key={`${flow.namespace}/${flow.name}:${flow.version}`}><button className="flow-card-main" onClick={() => open(flow)} aria-label={`${zh ? '预览' : 'Preview'} · ${flow.title || flow.name}`}><small>{flow.namespace}/{flow.name}</small><h3>{flow.title || flow.name}</h3><small>{flow.version} · {zh ? `${flow.nodes || 0} 个节点` : `${flow.nodes || 0} nodes`}</small><p>{flow.summary}</p></button><button className="flow-card-action" disabled={busy} onClick={() => void install(flow)}><Download size={15}/>{update ? (zh ? '更新本地' : 'Update local') : (zh ? '下载到本地' : 'Download')}</button></article> })}</div>
}

function FlowHubPreview({ flow, item, local, zh, busy, back, install }: { flow: FlowDetail; item: FlowHubSummary; local: boolean; zh: boolean; busy: boolean; back: () => void; install: (flow: FlowHubSummary) => Promise<void> }) {
  return <section className="workspace-page flow-template-editor flow-hub-preview">
    <header className="editor-toolbar">
      <button className="back-button" aria-label={zh ? '返回 Flow 库' : 'Back to Flow library'} title={zh ? '返回 Flow 库' : 'Back to Flow library'} onClick={back}><ArrowLeft size={15}/></button>
      <div><h1>{flow.name || item.title || item.name}</h1><small>{item.namespace}/{item.name}:{item.version} · {zh ? '只读预览' : 'Read-only preview'}</small></div>
      <div className="editor-actions"><button className="primary-button" disabled={busy} onClick={() => void install(item)}><Download size={16}/>{local ? (zh ? '更新本地' : 'Update local') : (zh ? '下载到本地' : 'Download')}</button></div>
    </header>
    <div className="flow-template-body"><FlowTemplatePreview flow={flow} zh={zh} /></div>
  </section>
}

// 节点串：按先后分层，同一层并列的节点用“ / ”连起来，层与层之间用箭头。
export function stageChain(flow: FlowSummary) {
  const nodes = flow.nodes || []
  const ids = new Set(nodes.map(node => node.id)), level = new Map<string, number>()
  const depth = (id: string, seen: Set<string>): number => {
    if (level.has(id)) return level.get(id)!
    if (seen.has(id)) return 0
    seen.add(id)
    const node = nodes.find(item => item.id === id)
    const value = Math.max(-1, ...(node?.dependencies || []).filter(dep => ids.has(dep)).map(dep => depth(dep, seen))) + 1
    level.set(id, value)
    return value
  }
  const layers: string[][] = []
  for (const node of nodes) (layers[depth(node.id, new Set())] ||= []).push(node.title || node.id)
  return layers.filter(Boolean).map(layer => layer.join(' / ')).join(' → ')
}

// 简介可能是带列表和约束的长 Markdown，卡片只取第一段纯文本。
export function flowSummaryText(text: string) {
  const paragraph = text.trim().split(/\n\s*\n/)[0] || ''
  return paragraph.replace(/^\s*(#+|[-*+]|\d+[.)])\s+/gm, '').replace(/[*_`>]/g, '').replace(/\s+/g, ' ').trim()
}

type CardAction = { label: string; icon: ReactNode; danger?: boolean; run: () => void }
function FlowCardMenu({ name, zh, busy, actions }: { name: string; zh: boolean; busy: boolean; actions: CardAction[][] }) {
  const [open, setOpen] = useState(false), menu = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  useEffect(() => { if (open) menu.current?.querySelector<HTMLButtonElement>('[role=menuitem]')?.focus() }, [open])
  const close = () => { setOpen(false); trigger.current?.focus() }
  const rect = trigger.current?.getBoundingClientRect()
  return <div className="flow-card-menu" onKeyDown={e => {
    if (e.key === 'Escape' && open) { e.stopPropagation(); close() }
    if (open && ['ArrowDown', 'ArrowUp'].includes(e.key)) { e.preventDefault(); const items = Array.from(menu.current!.querySelectorAll<HTMLButtonElement>('[role=menuitem]')); const index = items.indexOf(document.activeElement as HTMLButtonElement); items[(index + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus() }
  }}>
    <button ref={trigger} type="button" className="flow-card-more" aria-label={`${zh ? '更多操作' : 'More actions'} · ${name}`} title={zh ? '更多操作' : 'More actions'} aria-haspopup="menu" aria-expanded={open} disabled={busy} onClick={() => setOpen(!open)}><MoreHorizontal size={16}/></button>
    {/* 卡片悬停时有位移，fixed 菜单必须挂到 body 才能按视口定位。 */}
    {open && createPortal(<>
      <button type="button" className="recent-menu-backdrop" tabIndex={-1} aria-label={zh ? '关闭菜单' : 'Close menu'} onPointerDown={() => setOpen(false)}/>
      <div ref={menu} className="recent-menu flow-card-menu-list" role="menu" aria-label={name} style={{ left: Math.max(8, Math.min((rect?.right ?? 200) - 204, window.innerWidth - 212)), top: Math.min((rect?.bottom ?? 80) + 4, window.innerHeight - 160) }}>
        {actions.map((group, index) => <div className="recent-menu-group" key={index}>{group.map(action => <button type="button" role="menuitem" key={action.label} className={`recent-menu-item ${action.danger ? 'danger' : ''}`} disabled={busy} onClick={() => { setOpen(false); action.run() }}>{action.icon}{action.label}</button>)}</div>)}
      </div>
    </>, document.body)}
  </div>
}

function hasLocalPackage(flows: FlowSummary[], item: FlowHubSummary) {
  // 与后端一致：只有记录了该包来源的本地 Flow 会被更新，同名或同 ID 的 Flow 会安装为独立副本。
  return flows.some(flow => flow.source?.namespace === item.namespace && flow.source?.name === item.name)
}


function PublishFlow({ flow, zh, busy, close, submit }: { flow: FlowSummary; zh: boolean; busy: boolean; close: () => void; submit: (value: { flow_id: string; version: string }) => Promise<void> }) {
  const [version, setVersion] = useState(nextFlowHubVersion(flow))
  return <div className="flow-publish-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget && !busy) close() }}><form className="flow-publish-dialog flow-publish-compact" aria-label={zh ? '发布 Flow' : 'Publish Flow'} onSubmit={event => { event.preventDefault(); void submit({ flow_id: flow.id, version }) }}><h3>{flow.source ? (zh ? '发布新版本' : 'Publish new version') : (zh ? '发布到 FlowHub' : 'Publish to FlowHub')}</h3><div className="flow-publish-fields"><label>{zh ? '版本' : 'Version'}<input required pattern="(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9a-z\-]+(\.[0-9a-z\-]+)*)?" title={zh ? '小写语义化版本，例如 1.2.0 或 1.2.0-rc.1' : 'Lowercase semantic version, such as 1.2.0 or 1.2.0-rc.1'} value={version} onChange={e => setVersion(e.target.value)}/></label></div><div><button type="button" onClick={close} disabled={busy}>{zh ? '取消' : 'Cancel'}</button><button className="primary" disabled={busy}>{busy ? (zh ? '发布中…' : 'Publishing…') : (zh ? '发布' : 'Publish')}</button></div></form></div>
}

function nextFlowHubVersion(flow: FlowSummary) {
  const match = flow.source?.version.match(/^(\d+)\.(\d+)\.(\d+)$/)
  return match ? `${match[1]}.${match[2]}.${Number(match[3]) + 1}` : `0.${flow.revision}.0`
}

function CreateFlow({ zh, busy, close, submit }: { zh: boolean; busy: boolean; close: () => void; submit: (value: { name: string; description: string }) => Promise<void> }) {
  const [name, setName] = useState(''), [description, setDescription] = useState('')
  return <div className="flow-publish-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget && !busy) close() }}><form className="flow-publish-dialog flow-publish-compact" aria-label={zh ? '新建 Flow' : 'New Flow'} onSubmit={event => { event.preventDefault(); void submit({ name: name.trim(), description: description.trim() }) }}><h3>{zh ? '新建 Flow' : 'New Flow'}</h3><div className="flow-publish-fields"><label>{zh ? '名称' : 'Name'}<input required autoFocus value={name} onChange={e => setName(e.target.value)}/></label><label>{zh ? '流程描述' : 'Description'}<textarea rows={3} value={description} onChange={e => setDescription(e.target.value)} placeholder={zh ? '这个流程解决什么问题？可稍后在编辑器中补充。' : 'What does this flow deliver? You can fill this in later.'}/></label></div><div><button type="button" onClick={close} disabled={busy}>{zh ? '取消' : 'Cancel'}</button><button className="primary" disabled={busy || !name.trim()}>{busy ? (zh ? '创建中…' : 'Creating…') : (zh ? '创建并编辑' : 'Create and edit')}</button></div></form></div>
}

// FlowHub 连不上时给出能直接处理的说明，原始错误折叠在详细信息里。
const friendlyFlowError = friendlyFlowHubError

// 导出文件由浏览器保存；文件名沿用 Flow 标识与版本，便于再次导入时辨认。
export function flowFileName(flow: FlowSummary) {
  const base = flow.id.replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^[-._]+|[-._]+$/g, '')
  return `${base || 'flow'}-r${flow.revision}.flow.json`
}

function saveJSONFile(value: unknown, name: string) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(value, null, 2)], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url
  link.download = name
  document.body.appendChild(link)
  link.click()
  link.remove()
  // 桌面端 WebKit 异步读取 blob 开始下载，立即撤销会让下载拿不到内容。
  setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

const ignoreDirty = () => {}
export function TaskFlowReference({ reference, zh }: { reference: { name: string; version: string; guidance: string }; zh: boolean }) {
  return <details className="task-flow-reference"><summary>{zh ? 'Flow 参考' : 'Flow reference'} · {reference.name} · {reference.version}</summary><p>{zh ? '创建任务时保存的参考，不是强制执行流程。' : 'Reference saved when this task was created, not a mandatory workflow.'}</p><pre>{reference.guidance}</pre></details>
}
