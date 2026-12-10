import { useEffect, useState } from 'react'
import { AlertTriangle, ArrowLeft, ExternalLink, Eye, FileText, FolderOpen, History, Link2, LoaderCircle, MonitorPlay, Package, SquareArrowOutUpRight, Trash2 } from 'lucide-react'
import { API_URL, ApiError, apiTransport, onPhone } from '../api'
import { externalLink } from '../externalLink'
import { taskAPI } from './api'
import { FilePreview, formatSize, previewKind, type PreviewFile } from './FilePreview'
import type { Task, TaskArtifact, TaskOutput } from './model'
import { TASK_SNAPSHOT_EVENT } from './useTasks'

export function taskArtifactURL(taskID: string, artifactID: string) { return `${API_URL}/api/tasks/${encodeURIComponent(taskID)}/artifacts/${encodeURIComponent(artifactID)}` }
// 过程里读过的图片：按工作目录内的路径预览，服务端只认位图。
// 把文档里引用的图片路径换算成相对文档所在目录的路径（绝对路径原样）；跳出根目录的返回空。服务端还会再限制在任务目录内。
export function resolveBeside(document: string, src: string) {
  if (/^([a-z]:)?[\\/]/i.test(src)) return src
  const windows = /^[a-z]:\\/i.test(document) || (document.includes('\\') && !document.includes('/'))
  const parts = document.split(/[\\/]/).slice(0, -1)
  for (const part of src.split(/[\\/]/)) {
    if (!part || part === '.') continue
    if (part === '..') { if (!parts.length || parts.length === 1 && /^([a-z]:)?$/i.test(parts[0])) return ''; parts.pop() } else parts.push(part)
  }
  return parts.join(windows ? '\\' : '/')
}
export function taskFileURL(taskID: string, path: string) { return `${API_URL}/api/tasks/${encodeURIComponent(taskID)}/files?path=${encodeURIComponent(path)}` }
export function taskArtifactDisplayName(artifact: TaskArtifact, outputs?: TaskOutput[]) {
  const title = outputs?.find(output => output.id === artifact.output_id || output.artifact_id === artifact.id)?.title?.trim()
  if (!title) return artifact.name
  const extension = artifact.name.match(/(\.[^.\/]+)$/)?.[1] || ''
  return extension && !title.toLocaleLowerCase().endsWith(extension.toLocaleLowerCase()) ? `${title}${extension}` : title
}
// 预览弹窗挂在 body 上：结果浮层的「点外面收起」「移开收起」「Esc 收起」都要把它当成自己的一部分，否则一点预览浮层就收起、预览跟着被卸掉。
export function artifactPreviewOpen() { return !!document.querySelector('.fp-backdrop') }
export function insideArtifactPreview(target: EventTarget | null) { return target instanceof Element && !!target.closest('.fp-backdrop') }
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
function OpenArtifactButtons({ artifact, name, zh, opener, className, iconSize = 15 }: { artifact: TaskArtifact; name: string; zh: boolean; opener: ReturnType<typeof useArtifactOpener>; className?: string; iconSize?: number }) {
  const busy = opener.opening === artifact.id
  const phone = onPhone()
  const openLabel = phone ? (zh ? '保存到手机' : 'Save to phone') : (zh ? '用默认应用打开' : 'Open with default app'), revealLabel = zh ? '打开所在文件夹' : 'Show in folder'
  return <>
    {!phone && <button type="button" className={className} disabled={busy} onClick={() => void opener.open(artifact, true)} aria-label={`${revealLabel} · ${name}`} title={revealLabel}><FolderOpen size={iconSize} /></button>}
    <button type="button" className={className} disabled={busy} onClick={() => void opener.open(artifact)} aria-label={`${openLabel} · ${name}`} title={openLabel}>{busy ? <LoaderCircle size={iconSize} className="spin" /> : <SquareArrowOutUpRight size={iconSize} />}</button>
  </>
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

function versionTime(value: string, zh: boolean) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString(zh ? 'zh-CN' : 'en', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

// 预览：同一组文件放进统一预览（左右切换）；交付物有多个版本时顶栏多一个「历史版本」，在白纸上列出各版本：
// 每版可预览、用默认应用打开，旧版本可删（最新版就是交付物本身，不能删）。versions 从旧到新。
type ViewerEntry = { artifact: TaskArtifact; name: string; versions?: TaskArtifact[]; path?: string }
function ArtifactViewer({ taskID, entries, start, startInList, zh, close, opener }: { taskID: string; entries: ViewerEntry[]; start: number; startInList?: boolean; zh: boolean; close: () => void; opener: ReturnType<typeof useArtifactOpener> }) {
  const [index, setIndex] = useState(start)
  const entry = entries[Math.min(index, entries.length - 1)]
  const [view, setView] = useState(startInList ? '' : entry.artifact.id)
  const [removed, setRemoved] = useState<string[]>([]), [confirming, setConfirming] = useState(''), [deleting, setDeleting] = useState(''), [failure, setFailure] = useState('')
  const list = (entry.versions?.length ? entry.versions : [entry.artifact]).filter(version => !removed.includes(version.id))
  const latest = list.at(-1)?.id || entry.artifact.id, multiple = list.length > 1
  const viewing = view ? list.find(version => version.id === view) || entry.artifact : undefined
  const number = (id: string) => list.findIndex(version => version.id === id) + 1
  function go(next: number) { setIndex(next); setView(entries[next].artifact.id); setConfirming(''); setFailure('') }
  async function remove(version: TaskArtifact) {
    setDeleting(version.id); setFailure('')
    try {
      const snapshot = await taskAPI.deleteVersion(taskID, version.id, zh ? 'zh-CN' : 'en')
      setRemoved(current => [...current, version.id]); setConfirming('')
      window.dispatchEvent(new CustomEvent(TASK_SNAPSHOT_EVENT, { detail: snapshot }))
    } catch (e) { setFailure((e as Error).message || (zh ? '没能删除这个版本' : 'Could not delete this version')) }
    finally { setDeleting('') }
  }
  const shown = viewing || entry.artifact
  const files: PreviewFile[] = entries.map((item, at) => {
    const artifact = at === index ? shown : item.artifact
    const beside = item.path ? (src: string) => { const at = resolveBeside(item.path!, src); return at ? taskFileURL(taskID, at) : undefined } : undefined
    return { key: item.artifact.id, name: item.name, size: artifact.size, url: taskArtifactURL(taskID, artifact.id), rev: `${artifact.id}:${artifact.sha256 || ''}`, imageURL: beside, assetURL: beside }
  })
  const meta = <>{viewing && multiple && (viewing.id === latest ? (zh ? ` · 第 ${number(viewing.id)} 版 · 当前` : ` · v${number(viewing.id)} · current`) : (zh ? ` · 第 ${number(viewing.id)} 版 · 旧版本` : ` · v${number(viewing.id)} · older`))}{!viewing && (zh ? ` · ${list.length} 个版本` : ` · ${list.length} versions`)}{opener.errors[shown.id] && <span className="fp-meta-error" role="alert"> · {opener.errors[shown.id]}</span>}</>
  const actions = <>
    {multiple && <button type="button" className="fp-tool" aria-pressed={!viewing} onClick={() => setView(viewing ? '' : latest)} aria-label={zh ? '历史版本' : 'Versions'} title={zh ? '历史版本' : 'Versions'}><History size={18} /></button>}
    {viewing && <OpenArtifactButtons artifact={viewing} name={entry.name} zh={zh} opener={opener} className="fp-tool" iconSize={18} />}
  </>
  const fallback = viewing && <button type="button" onClick={() => void opener.open(viewing)}>{onPhone() ? (zh ? '保存到手机' : 'Save to phone') : (zh ? '用默认应用打开' : 'Open with default app')}</button>
  const cover = viewing ? undefined : <div className="fp-paper is-versions">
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
  </div>
  return <FilePreview files={files} index={index} setIndex={go} close={close} zh={zh} actions={actions} fallback={fallback} cover={cover} meta={meta} label={viewing ? undefined : `${zh ? '历史版本' : 'Versions'} · ${entry.name}`} />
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
  const [preview, setPreview] = useState<{ start: number; list?: boolean }>()
  const opener = useArtifactOpener(task.id, zh)
  if (!outputs.length) return <>{empty ?? null}</>
  const artifacts = new Map((task.artifacts || []).map(artifact => [artifact.id, artifact]))
  // 话题里的一条消息只带它那一轮归档的版本：最新版不在这里就找这个产出的别的版本，别显示成“还没归档”。
  const artifactOf = (output: TaskOutput) => (output.artifact_id ? artifacts.get(output.artifact_id) : undefined) || [...artifacts.values()].filter(item => item.output_id === output.id || output.versions?.some(version => version.artifact_id === item.id)).at(-1)
  // 能打开的版本：话题里的消息只带了部分归档文件，没带的版本不列。
  const versionsOf = (output: TaskOutput) => (output.versions || []).map(version => artifacts.get(version.artifact_id)).filter((item): item is TaskArtifact => !!item)
  // 预览里能左右切换的：这一组里所有已归档、不是外链的文件。
  const entries = outputs.flatMap(output => { const artifact = output.type === 'file' && output.status !== 'invalid' ? artifactOf(output) : undefined; return artifact && !artifact.linked ? [{ output: output.id, artifact, name: taskArtifactDisplayName(artifact, outputs), versions: versionsOf(output), path: output.path }] : [] })
  const show = (id: string, list?: boolean) => setPreview({ start: Math.max(0, entries.findIndex(item => item.output === id)), list })
  return <ul className="task-output-list">{outputs.map(output => {
    const title = output.title?.trim() || output.id
    const url = safeURL(output.url)
    if (output.status === 'invalid') return <li key={output.id} className="task-output is-invalid"><AlertTriangle size={16} aria-hidden="true" /><div><strong>{title}</strong><small>{output.reason || (zh ? '无法登记' : 'Could not register')}</small></div></li>
    if (output.type === 'file') {
      const artifact = artifactOf(output), versionList = versionsOf(output)
      const versions = output.versions?.length || 0
      const name = artifact ? taskArtifactDisplayName(artifact, outputs) : title
      if (!artifact) return <li key={output.id} className="task-output is-pending"><FileText size={16} aria-hidden="true" /><div><strong>{title}</strong><small>{output.reason || (zh ? '正在归档…' : 'Archiving…')}</small></div></li>
      // 能预览的点开统一预览；预览不了的直接用默认应用打开（在预览里左右切到它时也有打开按钮）。
      const previewable = !artifact.linked && previewKind(artifact.name) !== 'unsupported'
      return <li key={output.id} className="task-output">
        {artifact.linked ? <Package size={16} aria-hidden="true" /> : <FileText size={16} aria-hidden="true" />}
        <div><button type="button" className="task-output-title" onClick={() => previewable ? show(output.id) : void opener.open(artifact)}>{name}</button>
          <small>{opener.errors[artifact.id] || <>{[formatSize(output.size), artifact.linked && output.path ? output.path : '', output.reason || ''].filter(Boolean).join(' · ')}{versions > 1 && <>{formatSize(output.size) || output.reason ? ' · ' : ''}{versionList.length > 1 ? <button type="button" className="task-output-versions" onClick={() => show(output.id, true)} aria-label={zh ? `${versions} 个版本 · ${name}` : `${versions} versions · ${name}`}><History size={11} aria-hidden="true" />{zh ? `${versions} 个版本` : `${versions} versions`}</button> : (zh ? `${versions} 个版本` : `${versions} versions`)}</>}</>}</small></div>
        <OpenArtifactButtons className="task-output-action" artifact={artifact} name={name} zh={zh} opener={opener} />
      </li>
    }
    if ((output.type === 'link' || output.type === 'preview') && url) return <li key={output.id} className="task-output">
      {output.type === 'preview' ? <MonitorPlay size={16} aria-hidden="true" /> : <Link2 size={16} aria-hidden="true" />}
      <div><a className="task-output-title" href={url} target="_blank" rel="noopener noreferrer" {...externalLink(url)}>{title}</a><small>{output.text || new URL(url).host}</small></div>
      <a className="task-output-action" href={url} target="_blank" rel="noopener noreferrer" aria-label={`${zh ? '打开' : 'Open'} · ${title}`} title={zh ? '打开' : 'Open'} {...externalLink(url)}><ExternalLink size={15} /></a>
    </li>
    return <li key={output.id} className="task-output"><FileText size={16} aria-hidden="true" /><div><strong>{title}</strong>{output.text && <small>{output.text}</small>}</div></li>
  })}{preview && entries.length > 0 && <ArtifactViewer taskID={task.id} entries={entries} start={Math.min(preview.start, entries.length - 1)} startInList={preview.list} zh={zh} close={() => setPreview(undefined)} opener={opener} />}</ul>
}

// 旧版本自动捕获、没有登记为产出的文件，按文件名合并成版本后列出。
// 带产出 ID 的版本归属于某个登记过的产出：仍登记时由产出列表展示，登记被撤回后就不再是交付物，这里也不显示。
export function LegacyArtifacts({ task, zh }: { task: Task; zh: boolean }) {
  const [preview, setPreview] = useState<number>()
  const opener = useArtifactOpener(task.id, zh)
  const latest = new Map<string, { artifact: TaskArtifact; count: number }>()
  for (const artifact of task.artifacts || []) {
    if (artifact.archived === false || artifact.output_id) continue
    const previous = latest.get(artifact.name)
    latest.set(artifact.name, { artifact: !previous || previous.artifact.created_at < artifact.created_at ? artifact : previous.artifact, count: (previous?.count || 0) + 1 })
  }
  if (!latest.size) return null
  const rows = [...latest.values()]
  return <ul className="task-output-list">{rows.map(({ artifact, count }, at) => <li key={artifact.id} className="task-output"><FileText size={16} aria-hidden="true" /><div><button type="button" className="task-output-title" onClick={() => previewKind(artifact.name) !== 'unsupported' ? setPreview(at) : void opener.open(artifact)}>{artifact.name}</button><small>{opener.errors[artifact.id] || [formatSize(artifact.size), count > 1 ? (zh ? `${count} 个版本` : `${count} versions`) : ''].filter(Boolean).join(' · ')}</small></div><OpenArtifactButtons className="task-output-action" artifact={artifact} name={artifact.name} zh={zh} opener={opener} /></li>)}{preview !== undefined && <ArtifactViewer taskID={task.id} entries={rows.map(({ artifact }) => ({ artifact, name: artifact.name }))} start={Math.min(preview, rows.length - 1)} zh={zh} close={() => setPreview(undefined)} opener={opener} />}</ul>
}
