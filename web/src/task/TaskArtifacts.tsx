import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { AlertTriangle, Download, ExternalLink, FileText, Link2, MonitorPlay, Package, X } from 'lucide-react'
import { API_URL } from '../api'
import { ArtifactDocument, boundedText } from './ArtifactDocument'
import type { Task, TaskArtifact, TaskOutput } from './model'

export function taskArtifactURL(taskID: string, artifactID: string) { return `${API_URL}/api/tasks/${encodeURIComponent(taskID)}/artifacts/${encodeURIComponent(artifactID)}` }
export function taskArtifactDisplayName(artifact: TaskArtifact, outputs?: TaskOutput[]) {
  const title = outputs?.find(output => output.id === artifact.output_id || output.artifact_id === artifact.id)?.title?.trim()
  if (!title) return artifact.name
  const extension = artifact.name.match(/(\.[^.\/]+)$/)?.[1] || ''
  return extension && !title.toLocaleLowerCase().endsWith(extension.toLocaleLowerCase()) ? `${title}${extension}` : title
}
export type TaskArtifactFormat = 'markdown' | 'pdf' | 'image' | 'text' | 'unsupported'
export function taskArtifactFormat(name: string): TaskArtifactFormat {
  if (/\.(md|markdown)$/i.test(name)) return 'markdown'
  if (/\.pdf$/i.test(name)) return 'pdf'
  if (/\.(png|jpe?g|gif|webp)$/i.test(name)) return 'image'
  if (/\.(txt|json|csv|log|ya?ml)$/i.test(name)) return 'text'
  return 'unsupported'
}

function TextPreview({ url, zh, markdown }: { url: string; zh: boolean; markdown?: boolean }) {
  const [text, setText] = useState<string>(), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); setText(undefined); setError('')
    void fetch(url, { signal: abort.signal, headers: { Accept: markdown ? 'text/plain, text/markdown' : 'text/plain' } }).then(async response => {
      if (!response.ok) throw new Error(`${zh ? '预览失败' : 'Preview failed'} (${response.status})`)
      const value = await boundedText(response); if (!abort.signal.aborted) setText(value)
    }).catch(e => { if (!abort.signal.aborted) setError((e as Error).message) })
    return () => abort.abort()
  }, [url, zh, markdown, retry])
  if (error) return <div role="alert">{error} <button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button></div>
  if (text === undefined) return <p role="status">{zh ? '正在加载预览…' : 'Loading preview…'}</p>
  if (!text) return <p>{zh ? '文档为空。' : 'This document is empty.'}</p>
  return markdown ? <ArtifactDocument text={text} markdown /> : <pre className="task-artifact-plain"><code>{text}</code></pre>
}

// 产物接口一律以 text/plain + sandbox CSP 返回原始字节；PDF 取回后在本地包成 application/pdf 的 Blob 再交给 iframe。
function PdfPreview({ url, title, zh }: { url: string; title: string; zh: boolean }) {
  const [src, setSrc] = useState(''), [failure, setFailure] = useState<number>(), [retry, setRetry] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); let objectURL = ''; setSrc(''); setFailure(undefined)
    void fetch(url, { signal: abort.signal }).then(async response => {
      if (abort.signal.aborted) return
      if (!response.ok) { void response.body?.cancel(); setFailure(response.status); return }
      const buffer = await response.arrayBuffer(); if (abort.signal.aborted) return
      objectURL = URL.createObjectURL(new Blob([buffer], { type: 'application/pdf' })); setSrc(objectURL)
    }).catch(() => { if (!abort.signal.aborted) setFailure(0) })
    return () => { abort.abort(); if (objectURL) URL.revokeObjectURL(objectURL) }
  }, [url, retry])
  if (failure !== undefined) return <div role="alert">{zh ? '预览失败' : 'Preview failed'}{failure ? ` (${failure})` : ''} <button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button></div>
  if (!src) return <p role="status">{zh ? '正在加载预览…' : 'Loading preview…'}</p>
  return <iframe title={title} src={src} />
}

function ArtifactPreview({ taskID, artifact, displayName, zh, close }: { taskID: string; artifact: TaskArtifact; displayName: string; zh: boolean; close: () => void }) {
  const url = taskArtifactURL(taskID, artifact.id), format = taskArtifactFormat(artifact.name)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') close() }
    document.addEventListener('keydown', onKey); return () => document.removeEventListener('keydown', onKey)
  }, [close])
  return createPortal(<div className="task-artifact-modal-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) close() }}>
    <section className="task-artifact-modal" role="dialog" aria-modal="true" aria-label={`${zh ? '预览' : 'Preview'} · ${displayName}`}>
      <header><strong>{displayName}</strong><div><a href={`${url}?download=1`} download={displayName} aria-label={`${zh ? '下载' : 'Download'} · ${displayName}`}><Download size={16} /></a><button aria-label={`${zh ? '关闭预览' : 'Close preview'} · ${displayName}`} onClick={close}><X size={18} /></button></div></header>
      <div className="task-artifact-modal-body">
        {format === 'markdown' && <TextPreview key={`${url}:${artifact.sha256}`} url={url} zh={zh} markdown />}
        {format === 'text' && <TextPreview key={`${url}:${artifact.sha256}`} url={url} zh={zh} />}
        {format === 'pdf' && <PdfPreview key={`${url}:${artifact.sha256}`} url={url} title={artifact.name} zh={zh} />}
        {format === 'image' && <img src={url} alt={artifact.name} />}
        {format === 'unsupported' && <p role="status">{zh ? '此格式无法在线预览，请下载后查看。' : 'This format cannot be previewed here. Download it to view.'}</p>}
      </div>
    </section>
  </div>, document.body)
}

function formatSize(size?: number) {
  if (!size) return ''
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / 1024 / 1024).toFixed(1)} MB`
}

function safeURL(value?: string) {
  try {
    const url = new URL(value || '')
    return ['http:', 'https:'].includes(url.protocol) && !url.username && !url.password ? url.href : ''
  } catch { return '' }
}

// 产出列表：文件（含版本）、链接、预览地址按真实状态展示；没能归档的产出直接显示原因。
export function TaskOutputList({ task, outputs, zh, empty }: { task: Task; outputs: TaskOutput[]; zh: boolean; empty?: React.ReactNode }) {
  const [preview, setPreview] = useState<{ artifact: TaskArtifact; name: string }>()
  if (!outputs.length) return <>{empty ?? null}</>
  const artifacts = new Map((task.artifacts || []).map(artifact => [artifact.id, artifact]))
  return <ul className="task-output-list">{outputs.map(output => {
    const title = output.title?.trim() || output.id
    const url = safeURL(output.url)
    if (output.status === 'invalid') return <li key={output.id} className="task-output is-invalid"><AlertTriangle size={16} aria-hidden="true" /><div><strong>{title}</strong><small>{output.reason || (zh ? '无法登记' : 'Could not register')}</small></div></li>
    if (output.type === 'file') {
      const artifact = output.artifact_id ? artifacts.get(output.artifact_id) : undefined
      const versions = output.versions?.length || 0
      const name = artifact ? taskArtifactDisplayName(artifact, outputs) : title
      if (!artifact) return <li key={output.id} className="task-output is-pending"><FileText size={16} aria-hidden="true" /><div><strong>{title}</strong><small>{output.reason || (zh ? '本轮结束后归档' : 'Archived when this turn ends')}</small></div></li>
      const previewable = !artifact.linked && taskArtifactFormat(artifact.name) !== 'unsupported'
      return <li key={output.id} className="task-output">
        {artifact.linked ? <Package size={16} aria-hidden="true" /> : <FileText size={16} aria-hidden="true" />}
        <div>{previewable ? <button type="button" className="task-output-title" onClick={() => setPreview({ artifact, name })}>{name}</button> : <strong>{name}</strong>}
          <small>{[formatSize(output.size), versions > 1 ? (zh ? `${versions} 个版本` : `${versions} versions`) : '', artifact.linked && output.path ? output.path : '', output.reason || ''].filter(Boolean).join(' · ')}</small></div>
        <a className="task-output-action" href={`${taskArtifactURL(task.id, artifact.id)}?download=1`} download={name} aria-label={`${zh ? '下载' : 'Download'} · ${name}`} title={zh ? '下载' : 'Download'}><Download size={15} /></a>
      </li>
    }
    if ((output.type === 'link' || output.type === 'preview') && url) return <li key={output.id} className="task-output">
      {output.type === 'preview' ? <MonitorPlay size={16} aria-hidden="true" /> : <Link2 size={16} aria-hidden="true" />}
      <div><a className="task-output-title" href={url} target="_blank" rel="noopener noreferrer">{title}</a><small>{output.text || new URL(url).host}</small></div>
      <a className="task-output-action" href={url} target="_blank" rel="noopener noreferrer" aria-label={`${zh ? '打开' : 'Open'} · ${title}`} title={zh ? '打开' : 'Open'}><ExternalLink size={15} /></a>
    </li>
    return <li key={output.id} className="task-output"><FileText size={16} aria-hidden="true" /><div><strong>{title}</strong>{output.text && <small>{output.text}</small>}</div></li>
  })}{preview && <ArtifactPreview taskID={task.id} artifact={preview.artifact} displayName={preview.name} zh={zh} close={() => setPreview(undefined)} />}</ul>
}

// 旧版本自动捕获、没有登记为产出的文件，按文件名合并成版本后列出。
// 带产出 ID 的版本归属于某个登记过的产出：仍登记时由产出列表展示，登记被撤回后就不再是交付物，这里也不显示。
export function LegacyArtifacts({ task, zh }: { task: Task; zh: boolean }) {
  const [preview, setPreview] = useState<TaskArtifact>()
  const latest = new Map<string, { artifact: TaskArtifact; count: number }>()
  for (const artifact of task.artifacts || []) {
    if (artifact.archived === false || artifact.output_id) continue
    const previous = latest.get(artifact.name)
    latest.set(artifact.name, { artifact: !previous || previous.artifact.created_at < artifact.created_at ? artifact : previous.artifact, count: (previous?.count || 0) + 1 })
  }
  if (!latest.size) return null
  return <ul className="task-output-list">{[...latest.values()].map(({ artifact, count }) => <li key={artifact.id} className="task-output"><FileText size={16} aria-hidden="true" /><div><button type="button" className="task-output-title" onClick={() => setPreview(artifact)}>{artifact.name}</button><small>{[formatSize(artifact.size), count > 1 ? (zh ? `${count} 个版本` : `${count} versions`) : ''].filter(Boolean).join(' · ')}</small></div><a className="task-output-action" href={`${taskArtifactURL(task.id, artifact.id)}?download=1`} download={artifact.name} aria-label={`${zh ? '下载' : 'Download'} · ${artifact.name}`}><Download size={15} /></a></li>)}{preview && <ArtifactPreview taskID={task.id} artifact={preview} displayName={preview.name} zh={zh} close={() => setPreview(undefined)} />}</ul>
}
