import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { AlertTriangle, ArrowLeft, ExternalLink, Eye, FileText, FolderOpen, History, Link2, LoaderCircle, MonitorPlay, Package, SquareArrowOutUpRight, Trash2, X } from 'lucide-react'
import { API_URL, ApiError, apiTransport, onPhone } from '../api'
import { useApiSrc } from '../apiMedia'
import { externalLink } from '../externalLink'
import { taskAPI } from './api'
import { ArtifactDocument, boundedText } from './ArtifactDocument'
import type { Task, TaskArtifact, TaskOutput } from './model'
import { TASK_SNAPSHOT_EVENT } from './useTasks'

export function taskArtifactURL(taskID: string, artifactID: string) { return `${API_URL}/api/tasks/${encodeURIComponent(taskID)}/artifacts/${encodeURIComponent(artifactID)}` }
// 过程里读过的图片：按工作目录内的路径预览，服务端只认位图。
export function taskFileURL(taskID: string, path: string) { return `${API_URL}/api/tasks/${encodeURIComponent(taskID)}/files?path=${encodeURIComponent(path)}` }
export function taskArtifactDisplayName(artifact: TaskArtifact, outputs?: TaskOutput[]) {
  const title = outputs?.find(output => output.id === artifact.output_id || output.artifact_id === artifact.id)?.title?.trim()
  if (!title) return artifact.name
  const extension = artifact.name.match(/(\.[^.\/]+)$/)?.[1] || ''
  return extension && !title.toLocaleLowerCase().endsWith(extension.toLocaleLowerCase()) ? `${title}${extension}` : title
}
// 预览弹窗挂在 body 上：结果浮层的「点外面收起」「移开收起」「Esc 收起」都要把它当成自己的一部分，否则一点预览浮层就收起、预览跟着被卸掉。
export function artifactPreviewOpen() { return !!document.querySelector('.task-artifact-modal-backdrop') }
export function insideArtifactPreview(target: EventTarget | null) { return target instanceof Element && !!target.closest('.task-artifact-modal-backdrop') }
export type TaskArtifactFormat = 'markdown' | 'pdf' | 'image' | 'text' | 'html' | 'unsupported'
export function taskArtifactFormat(name: string): TaskArtifactFormat {
  // 网页类产出在电脑上交给默认浏览器打开；手机上没有这条路，直接在预览里显示。
  if (/\.html?$/i.test(name) && onPhone()) return 'html'
  if (/\.(md|markdown)$/i.test(name)) return 'markdown'
  if (/\.pdf$/i.test(name)) return 'pdf'
  if (/\.(png|jpe?g|gif|webp)$/i.test(name)) return 'image'
  if (/\.(txt|json|csv|log|ya?ml)$/i.test(name)) return 'text'
  return 'unsupported'
}

// 产出是本机文件：交给系统默认应用打开，不走浏览器下载。失败原因按产出版本记下，显示在对应行里。
function useArtifactOpener(taskID: string, zh: boolean) {
  const [opening, setOpening] = useState(''), [errors, setErrors] = useState<Record<string, string>>({})
  async function open(artifact: TaskArtifact, reveal = false) {
    setOpening(artifact.id); setErrors(({ [artifact.id]: _, ...rest }) => rest)
    try { if (onPhone()) await saveToPhone(taskID, artifact); else await taskAPI.openArtifact(taskID, artifact.id, zh ? 'zh-CN' : 'en', reveal) }
    catch (e) {
      // 路由不存在时服务端返回纯文本 “404 page not found”：后端还是没有打开接口的旧版本。
      const stale = e instanceof ApiError && e.status === 404 && /page not found/i.test(e.message)
      const message = stale ? (zh ? '后端版本过旧，请重新构建并重启 Milo 后再打开' : 'The backend is out of date. Rebuild and restart Milo, then try again.') : (e as Error).message || (zh ? '没能打开文件' : 'Could not open the file')
      setErrors(current => ({ ...current, [artifact.id]: message }))
    }
    finally { setOpening(current => current === artifact.id ? '' : current) }
  }
  return { open, opening, errors }
}

// 用默认应用打开、在访达/资源管理器里显示所在文件夹，两个按钮成对出现。
function OpenArtifactButtons({ artifact, name, zh, opener, className }: { artifact: TaskArtifact; name: string; zh: boolean; opener: ReturnType<typeof useArtifactOpener>; className?: string }) {
  const busy = opener.opening === artifact.id
  const phone = onPhone()
  const openLabel = phone ? (zh ? '保存到手机' : 'Save to phone') : (zh ? '用默认应用打开' : 'Open with default app'), revealLabel = zh ? '打开所在文件夹' : 'Show in folder'
  return <>
    {!phone && <button type="button" className={className} disabled={busy} onClick={() => void opener.open(artifact, true)} aria-label={`${revealLabel} · ${name}`} title={revealLabel}><FolderOpen size={15} /></button>}
    <button type="button" className={className} disabled={busy} onClick={() => void opener.open(artifact)} aria-label={`${openLabel} · ${name}`} title={openLabel}>{busy ? <LoaderCircle size={15} className="spin" /> : <SquareArrowOutUpRight size={15} />}</button>
  </>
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

// 手机上预览网页类产出：取回内容后放进隔离的框里显示。框没有同源权限，读不到这个界面的任何数据（包括配对凭据），
// 也不能把整个界面带走；页面自己的脚本可以运行，所以单文件的网页、小游戏能直接看。引用旁边其他文件的页面只能显示它自己那部分。
const HTML_PREVIEW_LIMIT = 8 << 20
function HtmlPreview({ url, title, zh }: { url: string; title: string; zh: boolean }) {
  const [text, setText] = useState<string>(), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); setText(undefined); setError('')
    void fetch(url, { signal: abort.signal }).then(async response => {
      if (!response.ok) throw new Error(`${zh ? '预览失败' : 'Preview failed'} (${response.status})`)
      const value = await boundedText(response, HTML_PREVIEW_LIMIT); if (!abort.signal.aborted) setText(value)
    }).catch(e => { if (!abort.signal.aborted) setError((e as Error).message === 'too-large' ? (zh ? '文件太大，无法在这里预览，可以保存到手机后打开。' : 'Too large to preview here. Save it to your phone to open it.') : (e as Error).message) })
    return () => abort.abort()
  }, [url, zh, retry])
  if (error) return <div role="alert">{error} <button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button></div>
  if (text === undefined) return <p role="status">{zh ? '正在加载预览…' : 'Loading preview…'}</p>
  return <iframe title={title} className="task-artifact-html" sandbox="allow-scripts allow-forms allow-pointer-lock" srcDoc={text} />
}

function ArtifactImage({ url, name, zh }: { url: string; name: string; zh: boolean }) {
  const { src, failed } = useApiSrc(url)
  if (failed) return <div role="alert">{zh ? '图片加载失败' : 'Could not load the image'}</div>
  if (!src) return <p role="status">{zh ? '正在加载预览…' : 'Loading preview…'}</p>
  return <img src={src} alt={name} />
}

// 在手机上「打开」产出：App 里经加密通道取回文件，交给原生外壳存到手机并调出系统的分享 / 打开方式；
// 手机网页里交给浏览器下载。
async function saveToPhone(taskID: string, artifact: TaskArtifact) {
  const url = taskArtifactURL(taskID, artifact.id), via = apiTransport()
  if (!via) { window.open(url, '_blank', 'noopener'); return }
  if (!window.ReactNativeWebView) throw new Error('save unavailable')
  const response = await via.fetch(url)
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const bytes = new Uint8Array(await response.arrayBuffer())
  let binary = ''
  for (let at = 0; at < bytes.length; at += 0x8000) binary += String.fromCharCode(...bytes.subarray(at, at + 0x8000))
  window.ReactNativeWebView.postMessage(JSON.stringify({ type: 'save', name: artifact.name, mime: response.headers.get('Content-Type') || 'application/octet-stream', data: btoa(binary) }))
}

function ArtifactBody({ taskID, artifact, zh }: { taskID: string; artifact: TaskArtifact; zh: boolean }) {
  const url = taskArtifactURL(taskID, artifact.id), format = taskArtifactFormat(artifact.name)
  return <>
    {format === 'markdown' && <TextPreview key={`${url}:${artifact.sha256}`} url={url} zh={zh} markdown />}
    {format === 'text' && <TextPreview key={`${url}:${artifact.sha256}`} url={url} zh={zh} />}
    {format === 'pdf' && <PdfPreview key={`${url}:${artifact.sha256}`} url={url} title={artifact.name} zh={zh} />}
    {format === 'image' && <ArtifactImage url={url} name={artifact.name} zh={zh} />}
    {format === 'html' && <HtmlPreview key={`${url}:${artifact.sha256}`} url={url} title={artifact.name} zh={zh} />}
    {format === 'unsupported' && <p role="status">{onPhone() ? (zh ? '此格式无法在这里预览，可以保存到手机后打开。' : 'This format cannot be previewed here. Save it to your phone to open it.') : (zh ? '此格式无法在这里预览，请用本机默认应用打开。' : 'This format cannot be previewed here. Open it with the default app.')}</p>}
  </>
}

function versionTime(value: string, zh: boolean) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString(zh ? 'zh-CN' : 'en', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

// 预览弹窗；交付物有多个版本时同一个弹窗里还有版本列表：每版可预览、用默认应用打开，旧版本可删（最新版就是交付物本身，不能删）。
// versions 从旧到新；view 是正在预览的版本 ID，空表示在看列表。
function ArtifactPreview({ taskID, artifact, versions, startInList, displayName, zh, close, opener }: { taskID: string; artifact: TaskArtifact; versions?: TaskArtifact[]; startInList?: boolean; displayName: string; zh: boolean; close: () => void; opener: ReturnType<typeof useArtifactOpener> }) {
  const [view, setView] = useState(startInList ? '' : artifact.id)
  const [removed, setRemoved] = useState<string[]>([]), [confirming, setConfirming] = useState(''), [deleting, setDeleting] = useState(''), [failure, setFailure] = useState('')
  const list = (versions || [artifact]).filter(version => !removed.includes(version.id))
  const latest = list.at(-1)?.id || artifact.id, multiple = list.length > 1
  const viewing = view ? list.find(version => version.id === view) || artifact : undefined
  const number = (id: string) => list.findIndex(version => version.id === id) + 1
  useEffect(() => {
    // 捕获阶段先拿到 Esc 并截住：只关预览，外面的结果浮层留着。
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') { event.stopPropagation(); close() } }
    window.addEventListener('keydown', onKey, true); return () => window.removeEventListener('keydown', onKey, true)
  }, [close])
  async function remove(version: TaskArtifact) {
    setDeleting(version.id); setFailure('')
    try {
      const snapshot = await taskAPI.deleteVersion(taskID, version.id, zh ? 'zh-CN' : 'en')
      setRemoved(current => [...current, version.id]); setConfirming('')
      window.dispatchEvent(new CustomEvent(TASK_SNAPSHOT_EVENT, { detail: snapshot }))
    } catch (e) { setFailure((e as Error).message || (zh ? '没能删除这个版本' : 'Could not delete this version')) }
    finally { setDeleting('') }
  }
  const label = viewing ? `${zh ? '预览' : 'Preview'} · ${displayName}` : `${zh ? '历史版本' : 'Versions'} · ${displayName}`
  return createPortal(<div className="task-artifact-modal-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) close() }}>
    <section className="task-artifact-modal" role="dialog" aria-modal="true" aria-label={label}>
      <header>
        <div className="task-artifact-modal-title">
          {viewing && multiple && <button type="button" onClick={() => setView('')} aria-label={zh ? '全部版本' : 'All versions'} title={zh ? '全部版本' : 'All versions'}><ArrowLeft size={16} /></button>}
          <strong>{displayName}</strong>
          {viewing && multiple && <small>{viewing.id === latest ? (zh ? `第 ${number(viewing.id)} 版 · 当前` : `v${number(viewing.id)} · current`) : (zh ? `第 ${number(viewing.id)} 版 · 旧版本` : `v${number(viewing.id)} · older`)}</small>}
          {!viewing && <small>{zh ? `${list.length} 个版本` : `${list.length} versions`}</small>}
        </div>
        <div>{viewing && <OpenArtifactButtons artifact={viewing} name={displayName} zh={zh} opener={opener} />}<button aria-label={`${zh ? '关闭预览' : 'Close preview'} · ${displayName}`} onClick={close}><X size={18} /></button></div>
      </header>
      <div className="task-artifact-modal-body">
        {viewing && opener.errors[viewing.id] && <p role="alert">{opener.errors[viewing.id]}</p>}
        {viewing ? <ArtifactBody taskID={taskID} artifact={viewing} zh={zh} /> : <>
          {failure && <p role="alert" className="task-version-error">{failure}</p>}
          <ol className="task-version-list" aria-label={zh ? '历史版本' : 'Versions'}>{[...list].reverse().map(version => {
            const current = version.id === latest, name = zh ? `第 ${number(version.id)} 版` : `Version ${number(version.id)}`
            return <li key={version.id} className="task-version">
              <button type="button" className="task-version-main" onClick={() => setView(version.id)} aria-label={`${zh ? '预览' : 'Preview'} · ${name}`}>
                <strong>{name}{current && <span className="task-version-tag">{zh ? '当前' : 'Current'}</span>}</strong>
                <small>{[versionTime(version.created_at, zh), formatSize(version.size), opener.errors[version.id] || ''].filter(Boolean).join(' · ')}</small>
              </button>
              {confirming === version.id ? <div className="task-version-confirm" role="group" aria-label={zh ? `确认删除${name}` : `Confirm deleting ${name}`}>
                <span>{zh ? '删除这个版本？' : 'Delete this version?'}</span>
                <button type="button" className="is-danger" disabled={deleting === version.id} onClick={() => void remove(version)}>{deleting === version.id ? <LoaderCircle size={14} className="spin" /> : (zh ? '删除' : 'Delete')}</button>
                <button type="button" disabled={deleting === version.id} onClick={() => setConfirming('')}>{zh ? '取消' : 'Cancel'}</button>
              </div> : <div className="task-version-actions">
                <button type="button" className="task-output-action" onClick={() => setView(version.id)} aria-label={`${zh ? '预览' : 'Preview'} · ${name}`} title={zh ? '预览' : 'Preview'}><Eye size={15} /></button>
                <OpenArtifactButtons className="task-output-action" artifact={version} name={name} zh={zh} opener={opener} />
                {current ? <span className="task-version-spacer" aria-hidden="true" /> : <button type="button" className="task-output-action is-danger" onClick={() => { setFailure(''); setConfirming(version.id) }} aria-label={`${zh ? '删除' : 'Delete'} · ${name}`} title={zh ? '删除这个版本' : 'Delete this version'}><Trash2 size={15} /></button>}
              </div>}
            </li>
          })}</ol>
        </>}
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
// task 只用 id 和归档文件：群聊的验收面板拿的是别的任务的产出，没有整份任务。
export function TaskOutputList({ task, outputs, zh, empty }: { task: Pick<Task, 'id' | 'artifacts'>; outputs: TaskOutput[]; zh: boolean; empty?: React.ReactNode }) {
  const [preview, setPreview] = useState<{ artifact: TaskArtifact; name: string; versions: TaskArtifact[]; list?: boolean }>()
  const opener = useArtifactOpener(task.id, zh)
  if (!outputs.length) return <>{empty ?? null}</>
  const artifacts = new Map((task.artifacts || []).map(artifact => [artifact.id, artifact]))
  return <ul className="task-output-list">{outputs.map(output => {
    const title = output.title?.trim() || output.id
    const url = safeURL(output.url)
    if (output.status === 'invalid') return <li key={output.id} className="task-output is-invalid"><AlertTriangle size={16} aria-hidden="true" /><div><strong>{title}</strong><small>{output.reason || (zh ? '无法登记' : 'Could not register')}</small></div></li>
    if (output.type === 'file') {
      // 话题里的一条消息只带它那一轮归档的版本：最新版不在这里就找这个产出的别的版本，别显示成“还没归档”。
      const artifact = (output.artifact_id ? artifacts.get(output.artifact_id) : undefined) || [...artifacts.values()].filter(item => item.output_id === output.id || output.versions?.some(version => version.artifact_id === item.id)).at(-1)
      // 能打开的版本：话题里的消息只带了部分归档文件，没带的版本不列。
      const versionList = (output.versions || []).map(version => artifacts.get(version.artifact_id)).filter((item): item is TaskArtifact => !!item)
      const versions = output.versions?.length || 0
      const name = artifact ? taskArtifactDisplayName(artifact, outputs) : title
      if (!artifact) return <li key={output.id} className="task-output is-pending"><FileText size={16} aria-hidden="true" /><div><strong>{title}</strong><small>{output.reason || (zh ? '正在归档…' : 'Archiving…')}</small></div></li>
      const previewable = !artifact.linked && taskArtifactFormat(artifact.name) !== 'unsupported'
      return <li key={output.id} className="task-output">
        {artifact.linked ? <Package size={16} aria-hidden="true" /> : <FileText size={16} aria-hidden="true" />}
        <div><button type="button" className="task-output-title" onClick={() => previewable ? setPreview({ artifact, name, versions: versionList }) : void opener.open(artifact)}>{name}</button>
          <small>{opener.errors[artifact.id] || <>{[formatSize(output.size), artifact.linked && output.path ? output.path : '', output.reason || ''].filter(Boolean).join(' · ')}{versions > 1 && <>{formatSize(output.size) || output.reason ? ' · ' : ''}{versionList.length > 1 ? <button type="button" className="task-output-versions" onClick={() => setPreview({ artifact, name, versions: versionList, list: true })} aria-label={zh ? `${versions} 个版本 · ${name}` : `${versions} versions · ${name}`}><History size={11} aria-hidden="true" />{zh ? `${versions} 个版本` : `${versions} versions`}</button> : (zh ? `${versions} 个版本` : `${versions} versions`)}</>}</>}</small></div>
        <OpenArtifactButtons className="task-output-action" artifact={artifact} name={name} zh={zh} opener={opener} />
      </li>
    }
    if ((output.type === 'link' || output.type === 'preview') && url) return <li key={output.id} className="task-output">
      {output.type === 'preview' ? <MonitorPlay size={16} aria-hidden="true" /> : <Link2 size={16} aria-hidden="true" />}
      <div><a className="task-output-title" href={url} target="_blank" rel="noopener noreferrer" {...externalLink(url)}>{title}</a><small>{output.text || new URL(url).host}</small></div>
      <a className="task-output-action" href={url} target="_blank" rel="noopener noreferrer" aria-label={`${zh ? '打开' : 'Open'} · ${title}`} title={zh ? '打开' : 'Open'} {...externalLink(url)}><ExternalLink size={15} /></a>
    </li>
    return <li key={output.id} className="task-output"><FileText size={16} aria-hidden="true" /><div><strong>{title}</strong>{output.text && <small>{output.text}</small>}</div></li>
  })}{preview && <ArtifactPreview taskID={task.id} artifact={preview.artifact} versions={preview.versions} startInList={preview.list} displayName={preview.name} zh={zh} close={() => setPreview(undefined)} opener={opener} />}</ul>
}

// 旧版本自动捕获、没有登记为产出的文件，按文件名合并成版本后列出。
// 带产出 ID 的版本归属于某个登记过的产出：仍登记时由产出列表展示，登记被撤回后就不再是交付物，这里也不显示。
export function LegacyArtifacts({ task, zh }: { task: Task; zh: boolean }) {
  const [preview, setPreview] = useState<TaskArtifact>()
  const opener = useArtifactOpener(task.id, zh)
  const latest = new Map<string, { artifact: TaskArtifact; count: number }>()
  for (const artifact of task.artifacts || []) {
    if (artifact.archived === false || artifact.output_id) continue
    const previous = latest.get(artifact.name)
    latest.set(artifact.name, { artifact: !previous || previous.artifact.created_at < artifact.created_at ? artifact : previous.artifact, count: (previous?.count || 0) + 1 })
  }
  if (!latest.size) return null
  return <ul className="task-output-list">{[...latest.values()].map(({ artifact, count }) => <li key={artifact.id} className="task-output"><FileText size={16} aria-hidden="true" /><div><button type="button" className="task-output-title" onClick={() => taskArtifactFormat(artifact.name) !== 'unsupported' ? setPreview(artifact) : void opener.open(artifact)}>{artifact.name}</button><small>{opener.errors[artifact.id] || [formatSize(artifact.size), count > 1 ? (zh ? `${count} 个版本` : `${count} versions`) : ''].filter(Boolean).join(' · ')}</small></div><OpenArtifactButtons className="task-output-action" artifact={artifact} name={artifact.name} zh={zh} opener={opener} /></li>)}{preview && <ArtifactPreview taskID={task.id} artifact={preview} displayName={preview.name} zh={zh} close={() => setPreview(undefined)} opener={opener} />}</ul>
}
