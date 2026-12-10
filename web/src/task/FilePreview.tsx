import { Component, lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft, ChevronRight, Code2, File, FileAudio, FileCode2, FileImage, FileSpreadsheet, FileText, FileVideo, ListTree, Maximize2, Monitor, RotateCw, Smartphone, Tablet, WrapText, X } from 'lucide-react'
import { common, createLowlight } from 'lowlight'
import { MarkdownView } from './preview/MarkdownView'
// pdf.js 很大，打开 PDF 时才加载；加载失败也只影响这一个预览。
const PdfView = lazy(() => import('./preview/PdfView').then(module => ({ default: module.PdfView })))
import { ImageView } from './preview/ImageView'
import { inlineAssets } from './preview/html-assets'
import { detectCsvDelimiter, parseCsv } from './preview/csv'
import { boundedText } from './ArtifactDocument'
import './file-preview.css'

// 统一文件预览：深色全屏，顶栏是文件名、类型和大小、第几个 / 共几个，左右切换同一组文件；
// 每种格式一个查看器（交互参照 multica 的附件预览，代码是自己写的）。
// 产物接口一律按纯文本返回原始字节（不在本站执行），这里取回后按扩展名包成对应类型再显示。

export type PreviewKind = 'image' | 'pdf' | 'video' | 'audio' | 'markdown' | 'html' | 'table' | 'structured' | 'code' | 'unsupported'
// imageURL：Markdown 里引用的本地图片（相对文档所在目录）换成可取回的地址；不给就只显示替代文本。
// assetURL：网页引用的本地样式、脚本、图片、字体（相对网页所在目录）的取回地址。
export type PreviewFile = { key: string; name: string; size?: number; url: string; rev?: string; imageURL?: (path: string) => string | undefined; assetURL?: (path: string) => string | undefined }

const ext = (name: string) => { const base = name.toLowerCase().split(/[\\/]/).pop() || ''; const dot = base.lastIndexOf('.'); return dot > 0 ? base.slice(dot + 1) : base }
const IMAGE: Record<string, string> = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', svg: 'image/svg+xml', bmp: 'image/bmp', ico: 'image/x-icon', avif: 'image/avif' }
const VIDEO: Record<string, string> = { mp4: 'video/mp4', m4v: 'video/mp4', mov: 'video/quicktime', webm: 'video/webm', ogv: 'video/ogg' }
const AUDIO: Record<string, string> = { mp3: 'audio/mpeg', wav: 'audio/wav', m4a: 'audio/mp4', aac: 'audio/aac', ogg: 'audio/ogg', oga: 'audio/ogg', flac: 'audio/flac', opus: 'audio/ogg' }
// 代码和纯文本：扩展名 → 高亮用的语言（plaintext 不高亮）。
const LANGUAGE: Record<string, string> = {
  txt: 'plaintext', log: 'plaintext', text: 'plaintext', env: 'plaintext', gitignore: 'plaintext',
  xml: 'xml', css: 'css', scss: 'scss', less: 'less', yml: 'yaml', yaml: 'yaml', toml: 'ini', ini: 'ini', conf: 'ini', cfg: 'ini', properties: 'ini',
  sh: 'bash', bash: 'bash', zsh: 'bash', fish: 'bash', ps1: 'powershell', bat: 'dos',
  py: 'python', rb: 'ruby', go: 'go', rs: 'rust', ts: 'typescript', tsx: 'typescript', js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript',
  java: 'java', kt: 'kotlin', kts: 'kotlin', swift: 'swift', c: 'c', h: 'c', cc: 'cpp', cpp: 'cpp', hpp: 'cpp', m: 'objectivec', mm: 'objectivec', cs: 'csharp', php: 'php', lua: 'lua', sql: 'sql', r: 'r', dart: 'dart', scala: 'scala', pl: 'perl',
  graphql: 'graphql', gql: 'graphql', proto: 'protobuf', diff: 'diff', patch: 'diff', makefile: 'makefile', dockerfile: 'dockerfile', vue: 'xml', svelte: 'xml',
}
export function previewKind(name: string): PreviewKind {
  const e = ext(name)
  if (IMAGE[e]) return 'image'
  if (e === 'pdf') return 'pdf'
  if (VIDEO[e]) return 'video'
  if (AUDIO[e]) return 'audio'
  if (e === 'md' || e === 'markdown' || e === 'mdx') return 'markdown'
  if (e === 'html' || e === 'htm') return 'html'
  if (e === 'csv' || e === 'tsv') return 'table'
  if (e === 'json' || e === 'jsonl' || e === 'ndjson' || e === 'geojson') return 'structured'
  if (LANGUAGE[e]) return 'code'
  return 'unsupported'
}
function typeLabel(name: string) { const e = ext(name); return e && e !== name.toLowerCase() ? e.toUpperCase() : 'FILE' }
export function formatSize(size?: number) {
  if (!size) return ''
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / 1024 / 1024).toFixed(1)} MB`
}
function KindIcon({ kind, size = 18 }: { kind: PreviewKind; size?: number }) {
  const Icon = kind === 'image' ? FileImage : kind === 'video' ? FileVideo : kind === 'audio' ? FileAudio : kind === 'table' ? FileSpreadsheet : kind === 'html' || kind === 'structured' || kind === 'code' ? FileCode2 : kind === 'unsupported' ? File : FileText
  return <Icon size={size} aria-hidden="true" />
}

// ---------- 取内容 ----------
const TEXT_LIMIT = 4 << 20, MEDIA_LIMIT = 300 << 20
type Load<T> = { value?: T; error?: string }
function useLoad<T>(url: string, read: (response: Response) => Promise<T>, zh: boolean, deps: unknown[]): Load<T> & { retry: () => void } {
  const [state, setState] = useState<Load<T>>({}), [nonce, setNonce] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); setState({})
    void fetch(url, { signal: abort.signal }).then(async response => {
      if (!response.ok) { void response.body?.cancel(); throw new Error(`${zh ? '预览失败' : 'Preview failed'} (${response.status})`) }
      const value = await read(response); if (!abort.signal.aborted) setState({ value })
    }).catch(e => { if (!abort.signal.aborted) setState({ error: (e as Error).message === 'too-large' ? (zh ? '文件太大，没法在这里预览，可以用默认应用打开。' : 'Too large to preview here. Open it with the default app.') : (e as Error).message || (zh ? '预览失败' : 'Preview failed') }) })
    return () => abort.abort()
  }, [url, nonce, ...deps]) // eslint-disable-line react-hooks/exhaustive-deps
  return { ...state, retry: () => setNonce(n => n + 1) }
}
const useText = (url: string, zh: boolean) => useLoad(url, response => boundedText(response, TEXT_LIMIT), zh, [])
// 二进制内容包成本地地址：PDF、图片、音视频都这样给浏览器自己的播放器 / 查看器。
function useBlobURL(url: string, type: string, zh: boolean) {
  const state = useLoad(url, async response => {
    if (Number(response.headers.get('content-length')) > MEDIA_LIMIT) { void response.body?.cancel(); throw new Error('too-large') }
    return URL.createObjectURL(new Blob([await response.arrayBuffer()], { type }))
  }, zh, [type])
  useEffect(() => () => { if (state.value) URL.revokeObjectURL(state.value) }, [state.value])
  return state
}
function Status({ load, zh, children }: { load: Load<unknown> & { retry: () => void }; zh: boolean; children: () => ReactNode }) {
  if (load.error) return <div className="fp-message" role="alert"><p>{load.error}</p><button type="button" onClick={load.retry}>{zh ? '重试' : 'Retry'}</button></div>
  if (load.value === undefined) return <div className="fp-message" role="status"><p>{zh ? '正在加载…' : 'Loading…'}</p></div>
  return <>{children()}</>
}

// ---------- 代码高亮 ----------
const lowlight = createLowlight(common)
type HastNode = { type: string; value?: string; tagName?: string; properties?: { className?: string[] }; children?: HastNode[] }
function hastToReact(nodes: HastNode[] | undefined, key = ''): ReactNode[] {
  return (nodes || []).map((node, index) => {
    if (node.type === 'text') return node.value
    if (node.type === 'element') return <span key={`${key}${index}`} className={node.properties?.className?.join(' ')}>{hastToReact(node.children, `${key}${index}.`)}</span>
    return null
  })
}
// 太大的文件不高亮，免得卡住界面。
function highlight(code: string, language?: string): ReactNode {
  if (!language || language === 'plaintext' || code.length > 300_000 || !lowlight.registered(language)) return code
  try { return hastToReact(lowlight.highlight(language, code).children as HastNode[]) } catch { return code }
}
function CodeView({ code, language, wrap }: { code: string; language?: string; wrap: boolean }) {
  const lines = useMemo(() => code.split('\n').length, [code])
  const body = useMemo(() => highlight(code, language), [code, language])
  return <div className={`fp-code${wrap ? ' is-wrap' : ''}`}>
    <pre className="fp-code-lines" aria-hidden="true">{Array.from({ length: lines }, (_, i) => i + 1).join('\n')}</pre>
    <pre className="fp-code-body hljs"><code>{body}</code></pre>
  </div>
}

// ---------- Markdown ----------
// ---------- Markdown 阅读 ----------
// 标题够多（3 个以上）时左边放目录：点了跳过去，读到哪一节就高亮哪一节。窄屏不放目录。
type Heading = { id: string; text: string; level: number }
function MarkdownReader({ text, zh, imageURL }: { text: string; zh: boolean; imageURL?: (path: string) => string | undefined }) {
  const paper = useRef<HTMLDivElement>(null), [headings, setHeadings] = useState<Heading[]>([]), [current, setCurrent] = useState('')
  useLayoutEffect(() => {
    const root = paper.current?.querySelector('.fp-markdown')
    if (!root) { setHeadings([]); return }
    const all = [...root.querySelectorAll<HTMLElement>('h1[id], h2[id], h3[id]')].map(element => ({ id: element.id, text: element.textContent?.trim() || '', level: Number(element.tagName[1]) })).filter(item => item.text)
    // 只有一个一级标题（文档名）时它不进目录，二三级往上提一层。
    const top = all.filter(item => item.level === 1).length === 1 ? all.filter(item => item.level > 1) : all
    const base = Math.min(...top.map(item => item.level))
    setHeadings(top.length >= 3 ? top.map(item => ({ ...item, level: item.level - base })) : [])
  }, [text])
  useEffect(() => {
    const box = paper.current
    if (!box || !headings.length) return
    const update = () => {
      const edge = box.getBoundingClientRect().top + 96
      let at = headings[0].id
      for (const item of headings) { const element = document.getElementById(item.id); if (element && element.getBoundingClientRect().top <= edge) at = item.id }
      if (box.scrollTop + box.clientHeight >= box.scrollHeight - 4) at = headings[headings.length - 1].id
      setCurrent(at)
    }
    update(); box.addEventListener('scroll', update, { passive: true }); return () => box.removeEventListener('scroll', update)
  }, [headings])
  const jump = (id: string) => { const element = document.getElementById(id), box = paper.current; if (element && box) box.scrollTo({ top: element.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop - 24, behavior: 'smooth' }) }
  return <div ref={paper} className={`fp-paper is-reading${headings.length ? ' has-toc' : ''}`}>
    {headings.length > 0 && <nav className="fp-toc" aria-label={zh ? '目录' : 'Contents'}>
      <b>{zh ? '目录' : 'Contents'}</b>
      <ol>{headings.map(item => <li key={item.id} className={`is-level-${Math.min(item.level, 2)}`}><a href={`#${item.id}`} aria-current={current === item.id ? 'location' : undefined} onClick={event => { event.preventDefault(); jump(item.id) }}>{item.text}</a></li>)}</ol>
    </nav>}
    <article className="fp-reading">{headings.length > 0 && <details className="fp-toc-inline"><summary>{zh ? `目录 · ${headings.length} 节` : `Contents · ${headings.length}`}</summary><ol>{headings.map(item => <li key={item.id} className={`is-level-${Math.min(item.level, 2)}`}><a href={`#${item.id}`} onClick={event => { event.preventDefault(); (event.currentTarget.closest('details') as HTMLDetailsElement).open = false; jump(item.id) }}>{item.text}</a></li>)}</ol></details>}<MarkdownView text={text} zh={zh} imageURL={imageURL} /></article>
  </div>
}

// ---------- 表格（CSV / TSV） ----------
const ROW_LIMIT = 5000
const numeric = (value: string) => value.trim() !== '' && !Number.isNaN(Number(value.replace(/,/g, '')))
function TableView({ text, name, zh }: { text: string; name: string; zh: boolean }) {
  // 解析和分隔符识别用 Orca 的实现（逗号、分号、制表符、竖线自动识别）；太大的表格报错而不是卡住。
  const parsed = useMemo(() => { try { return { rows: parseCsv(text, detectCsvDelimiter(name, text), { maxCells: 2_000_000 }).rows.filter(row => row.some(value => value !== '')) } } catch { return { rows: [] as string[][], error: true } } }, [text, name])
  const rows = parsed.rows
  const [sort, setSort] = useState<{ column: number; desc: boolean }>()
  const header = rows[0] || [], body = rows.slice(1)
  const columns = Math.max(header.length, ...body.map(row => row.length))
  const numberColumns = useMemo(() => Array.from({ length: columns }, (_, c) => body.length > 0 && body.every(row => !row[c] || numeric(row[c]))), [body, columns])
  const sorted = useMemo(() => {
    const list = body.map((row, index) => ({ row, index }))
    if (!sort) return list
    const c = sort.column, n = numberColumns[c]
    return list.sort((a, b) => { const x = a.row[c] || '', y = b.row[c] || ''; const order = n ? Number(x.replace(/,/g, '')) - Number(y.replace(/,/g, '')) : x.localeCompare(y, zh ? 'zh-CN' : undefined); return sort.desc ? -order : order })
  }, [body, sort, numberColumns, zh])
  if ('error' in parsed) return <p className="fp-empty">{zh ? '表格太大，没法在这里预览，可以用默认应用打开。' : 'This table is too large to preview here.'}</p>
  if (!rows.length) return <p className="fp-empty">{zh ? '表格是空的。' : 'This table is empty.'}</p>
  const shown = sorted.slice(0, ROW_LIMIT)
  function toggle(column: number) { setSort(current => !current || current.column !== column ? { column, desc: false } : !current.desc ? { column, desc: true } : undefined) }
  return <div className="fp-table">
    <div className="fp-table-scroll"><table>
      <thead><tr><th className="fp-table-index" scope="col">#</th>{Array.from({ length: columns }, (_, c) => <th key={c} scope="col" className={numberColumns[c] ? 'is-number' : undefined} aria-sort={sort?.column === c ? (sort.desc ? 'descending' : 'ascending') : 'none'}><button type="button" onClick={() => toggle(c)}>{header[c] || `${zh ? '列' : 'Column'} ${c + 1}`}{sort?.column === c && <span aria-hidden="true">{sort.desc ? ' ↓' : ' ↑'}</span>}</button></th>)}</tr></thead>
      <tbody>{shown.map(({ row, index }) => <tr key={index}><td className="fp-table-index">{index + 1}</td>{Array.from({ length: columns }, (_, c) => <td key={c} className={numberColumns[c] ? 'is-number' : undefined}>{row[c] ?? ''}</td>)}</tr>)}</tbody>
    </table></div>
    <footer>{zh ? `${body.length} 行 · ${columns} 列` : `${body.length} rows · ${columns} columns`}{body.length > ROW_LIMIT && (zh ? `（只显示前 ${ROW_LIMIT} 行）` : ` (first ${ROW_LIMIT} shown)`)}</footer>
  </div>
}

// ---------- JSON 树 ----------
type Json = null | boolean | number | string | Json[] | { [key: string]: Json }
export function parseStructured(text: string, name: string): { value?: Json; error?: string } {
  try {
    if (['jsonl', 'ndjson'].includes(ext(name))) return { value: text.split('\n').filter(line => line.trim()).map(line => JSON.parse(line) as Json) }
    return { value: JSON.parse(text.replace(/^﻿/, '')) as Json }
  } catch (e) { return { error: (e as Error).message } }
}
function Scalar({ value }: { value: Json }) {
  if (typeof value === 'string') return <span className="fp-json-string">"{value}"</span>
  if (typeof value === 'number') return <span className="fp-json-number">{value}</span>
  if (typeof value === 'boolean') return <span className="fp-json-bool">{String(value)}</span>
  return <span className="fp-json-null">null</span>
}
// 收起时一行概要：{ id: 1, title: "…" }，太长截断。
function summary(value: Json, budget = 120): string {
  if (value === null || typeof value !== 'object') return typeof value === 'string' ? JSON.stringify(value) : String(value)
  const parts: string[] = []; let used = 4
  const entries = Array.isArray(value) ? value.map((item, i) => [String(i), item] as const) : Object.entries(value)
  for (const [key, item] of entries) {
    const text = (Array.isArray(value) ? '' : `${key}: `) + (item !== null && typeof item === 'object' ? (Array.isArray(item) ? `[${item.length}]` : '{…}') : summary(item, 40))
    if (used + text.length > budget) { parts.push('…'); break }
    parts.push(text); used += text.length + 2
  }
  return Array.isArray(value) ? `[ ${parts.join(', ')} ]` : `{ ${parts.join(', ')} }`
}
function JsonNode({ name, value, depth, zh }: { name?: string; value: Json; depth: number; zh: boolean }) {
  const branch = value !== null && typeof value === 'object'
  const [open, setOpen] = useState(depth < 2)
  const label = name !== undefined && <><span className="fp-json-key">{name}</span><span className="fp-json-punct">: </span></>
  if (!branch) return <div className="fp-json-row"><span className="fp-json-twisty" />{label}<Scalar value={value} /></div>
  const entries = Array.isArray(value) ? value.map((item, i) => [String(i), item] as const) : Object.entries(value)
  const count = Array.isArray(value) ? (zh ? `${entries.length} 项` : `${entries.length} items`) : (zh ? `${entries.length} 个键` : `${entries.length} keys`)
  return <div className="fp-json-branch">
    <button type="button" className="fp-json-row" aria-expanded={open} onClick={() => setOpen(v => !v)}><span className="fp-json-twisty"><ChevronRight size={14} aria-hidden="true" /></span>{label}{open ? <span className="fp-json-meta">{count}</span> : <span className="fp-json-summary">{summary(value)}</span>}</button>
    {open && <div className="fp-json-children">{entries.map(([key, item]) => <JsonNode key={key} name={key} value={item} depth={depth + 1} zh={zh} />)}</div>}
  </div>
}
function JsonTree({ value, zh }: { value: Json; zh: boolean }) {
  if (value === null || typeof value !== 'object') return <div className="fp-json"><Scalar value={value} /></div>
  const entries = Array.isArray(value) ? value.map((item, i) => [String(i), item] as const) : Object.entries(value)
  return <div className="fp-json">{entries.map(([key, item]) => <JsonNode key={key} name={key} value={item} depth={1} zh={zh} />)}</div>
}

// ---------- 网页 ----------
// 网页放进隔离的框：能跑自己的脚本，但没有同源权限，读不到 Milo 界面的任何数据，也不能跳走、弹窗、提交表单。
type Viewport = 'fit' | 'desktop' | 'tablet' | 'phone'
const VIEWPORT_WIDTH: Record<Viewport, number> = { fit: 0, desktop: 1280, tablet: 768, phone: 390 }
function HtmlFrame({ html, title, viewport }: { html: string; title: string; viewport: Viewport }) {
  const stage = useRef<HTMLDivElement>(null), [box, setBox] = useState({ width: 0, height: 0 })
  useLayoutEffect(() => {
    const element = stage.current; if (!element) return
    const measure = () => setBox({ width: element.clientWidth, height: element.clientHeight })
    measure(); const observer = new ResizeObserver(measure); observer.observe(element); return () => observer.disconnect()
  }, [])
  const width = VIEWPORT_WIDTH[viewport]
  const scale = width && box.width ? Math.min(1, box.width / width) : 1
  const frame = <iframe title={title} sandbox="allow-scripts allow-pointer-lock" srcDoc={html} />
  return <div ref={stage} className={`fp-html-stage is-${viewport}`}>
    {width ? <div className="fp-html-device" style={{ width: width * scale, height: box.height }}>
      <div style={{ width, height: box.height / scale, transform: `scale(${scale})`, transformOrigin: '0 0' }}>{frame}</div>
    </div> : frame}
  </div>
}

// 先把页面引用的本地文件嵌进去再显示；刷新按钮会重新取一遍。
function HtmlPage({ html, file, viewport, zh }: { html: string; file: PreviewFile; viewport: Viewport; zh: boolean }) {
  const [page, setPage] = useState<string>(), assetURL = useRef(file.assetURL)
  assetURL.current = file.assetURL
  useEffect(() => {
    const abort = new AbortController(); setPage(undefined)
    void inlineAssets(html, path => assetURL.current?.(path), abort.signal).catch(() => html).then(value => { if (!abort.signal.aborted) setPage(value) })
    return () => abort.abort()
  }, [html, file.url])
  return page === undefined ? <div className="fp-message" role="status"><p>{zh ? '正在加载…' : 'Loading…'}</p></div> : <HtmlFrame html={page} title={file.name} viewport={viewport} />
}

// ---------- 外壳 ----------
type Tools = { mode: 'tree' | 'source'; wrap: boolean; viewport: Viewport; reload: number }
// 窄屏（手机）上网页默认按电脑宽度排版再缩小：多数结果是给电脑做的，直接塞进手机宽度会挤坏排版。
const narrowScreen = () => typeof window !== 'undefined' && window.matchMedia?.('(max-width: 720px)').matches
const freshTools = (): Tools => ({ mode: 'tree', wrap: false, viewport: narrowScreen() ? 'desktop' : 'fit', reload: 0 })
function Tool({ label, active, onClick, children, disabled }: { label: string; active?: boolean; onClick: () => void; children: ReactNode; disabled?: boolean }) {
  return <button type="button" className="fp-tool" aria-label={label} title={label} aria-pressed={active} disabled={disabled} onClick={onClick}>{children}</button>
}

function Body({ file, kind, tools, zh, fallback }: { file: PreviewFile; kind: PreviewKind; tools: Tools; zh: boolean; fallback: ReactNode }) {
  switch (kind) {
    case 'image': return <ImageBody file={file} zh={zh} />
    case 'pdf': return <PdfBody file={file} zh={zh} />
    case 'video': return <MediaBody file={file} type={VIDEO[ext(file.name)]} zh={zh} render={src => <video className="fp-video" src={src} controls playsInline />} />
    case 'audio': return <MediaBody file={file} type={AUDIO[ext(file.name)]} zh={zh} render={src => <div className="fp-audio"><KindIcon kind="audio" size={40} /><strong>{file.name}</strong><audio src={src} controls /></div>} />
    case 'unsupported': return <div className="fp-unsupported"><KindIcon kind="unsupported" size={40} /><strong>{file.name}</strong><p>{zh ? '这种文件没法在这里预览' : 'This file cannot be previewed here'}</p>{fallback}</div>
    default: return <TextBody file={file} kind={kind} tools={tools} zh={zh} />
  }
}
function TextBody({ file, kind, tools, zh }: { file: PreviewFile; kind: PreviewKind; tools: Tools; zh: boolean }) {
  const load = useText(file.url, zh)
  return <Status load={load} zh={zh}>{() => {
    const text = load.value!
    if (kind === 'markdown') return <MarkdownReader text={text} zh={zh} imageURL={file.imageURL} />
    if (kind === 'table') return <div className="fp-paper is-table"><TableView text={text} name={file.name} zh={zh} /></div>
    if (kind === 'html') return tools.mode === 'source'
      ? <div className="fp-paper is-wide"><CodeView code={text} language="xml" wrap={tools.wrap} /></div>
      : <div className="fp-paper is-wide is-frame"><HtmlPage key={tools.reload} html={text} file={file} viewport={tools.viewport} zh={zh} /></div>
    if (kind === 'structured') {
      const parsed = parseStructured(text, file.name)
      if (tools.mode === 'tree' && parsed.error === undefined) return <div className="fp-paper is-wide"><JsonTree value={parsed.value!} zh={zh} /></div>
      const pretty = parsed.error === undefined && !['jsonl', 'ndjson'].includes(ext(file.name)) ? JSON.stringify(parsed.value, null, 2) : text
      return <div className="fp-paper is-wide">{parsed.error !== undefined && <p className="fp-parse-error" role="alert">{zh ? '内容不是有效的 JSON，按原文显示：' : 'Not valid JSON, showing the source: '}{parsed.error}</p>}<CodeView code={pretty} language="json" wrap={tools.wrap} /></div>
    }
    return <div className="fp-paper is-wide"><CodeView code={text} language={LANGUAGE[ext(file.name)]} wrap={tools.wrap} /></div>
  }}</Status>
}
function MediaBody({ file, type, zh, render }: { file: PreviewFile; type: string; zh: boolean; render: (src: string) => ReactNode }) {
  const load = useBlobURL(file.url, type, zh)
  return <Status load={load} zh={zh}>{() => render(load.value!)}</Status>
}
function ImageBody({ file, zh }: { file: PreviewFile; zh: boolean }) {
  return <MediaBody file={file} type={IMAGE[ext(file.name)]} zh={zh} render={src => <ImageView src={src} alt={file.name} zh={zh} />} />
}
// pdf.js 加载或运行出错（旧环境）时退回系统自带的 PDF 查看。
class PdfBoundary extends Component<{ data: ArrayBuffer; title: string; children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  render() { return this.state.failed ? <SystemPdf data={this.props.data} title={this.props.title} /> : this.props.children }
}
function SystemPdf({ data, title }: { data: ArrayBuffer; title: string }) {
  const [url, setURL] = useState('')
  useEffect(() => { const value = URL.createObjectURL(new Blob([data], { type: 'application/pdf' })); setURL(value); return () => URL.revokeObjectURL(value) }, [data])
  return url ? <iframe title={title} src={url} /> : null
}
// PDF 用 pdf.js 画（照 Orca），整份字节交给它。
function PdfBody({ file, zh }: { file: PreviewFile; zh: boolean }) {
  const load = useLoad(file.url, async response => {
    if (Number(response.headers.get('content-length')) > MEDIA_LIMIT) { void response.body?.cancel(); throw new Error('too-large') }
    return response.arrayBuffer()
  }, zh, [])
  return <Status load={load} zh={zh}>{() => <div className="fp-paper is-frame is-pdf"><PdfBoundary data={load.value!} title={file.name}><Suspense fallback={<div className="fp-message" role="status"><p>{zh ? '正在加载…' : 'Loading…'}</p></div>}><PdfView data={load.value!} title={file.name} zh={zh} /></Suspense></PdfBoundary></div>}</Status>
}

// files 是同一组可以左右切换的文件；actions 是顶栏右侧的操作（用默认应用打开、打开所在文件夹……），
// fallback 是没法预览时卡片里的按钮；cover 非空时盖住正文（例如历史版本列表）。
export function FilePreview({ files, index, setIndex, close, zh, actions, fallback, cover, meta, label }: { files: PreviewFile[]; index: number; setIndex: (index: number) => void; close: () => void; zh: boolean; actions?: ReactNode; fallback?: ReactNode; cover?: ReactNode; meta?: ReactNode; label?: string }) {
  const file = files[Math.min(index, files.length - 1)]
  const kind = previewKind(file.name)
  const [tools, setTools] = useState<Tools>(freshTools)
  useEffect(() => { setTools(freshTools()) }, [file.key])
  const patch = (value: Partial<Tools>) => setTools(current => ({ ...current, ...value }))
  const prev = index > 0, next = index < files.length - 1
  const latest = useRef({ prev, next, index, close, setIndex }); latest.current = { prev, next, index, close, setIndex }
  useEffect(() => {
    // 捕获阶段先拿到按键：Esc 只关预览，外面的浮层留着；输入框、框里的网页拿着焦点时不抢左右键。
    const onKey = (event: KeyboardEvent) => {
      const { prev, next, index, close, setIndex } = latest.current
      if (event.key === 'Escape') { event.stopPropagation(); close(); return }
      const target = event.target as HTMLElement | null
      if (target?.closest('input, textarea, select, [contenteditable=true], video, audio')) return
      if (event.key === 'ArrowLeft' && prev) { event.preventDefault(); setIndex(index - 1) }
      if (event.key === 'ArrowRight' && next) { event.preventDefault(); setIndex(index + 1) }
    }
    window.addEventListener('keydown', onKey, true); return () => window.removeEventListener('keydown', onKey, true)
  }, [])
  const closeButton = useRef<HTMLButtonElement>(null)
  useEffect(() => { closeButton.current?.focus({ preventScroll: true }) }, [])
  const wrapTool = <Tool label={zh ? '自动换行' : 'Wrap lines'} active={tools.wrap} onClick={() => patch({ wrap: !tools.wrap })}><WrapText size={18} /></Tool>
  const viewTools = cover ? null
    : kind === 'structured' ? <><Tool label={zh ? '树形' : 'Tree'} active={tools.mode === 'tree'} onClick={() => patch({ mode: 'tree' })}><ListTree size={18} /></Tool><Tool label={zh ? '源码' : 'Source'} active={tools.mode === 'source'} onClick={() => patch({ mode: 'source' })}><Code2 size={18} /></Tool>{tools.mode === 'source' && wrapTool}</>
    : kind === 'html' ? <>
      <Tool label={zh ? '重新加载' : 'Reload'} disabled={tools.mode === 'source'} onClick={() => patch({ reload: tools.reload + 1 })}><RotateCw size={18} /></Tool>
      <Tool label={zh ? '铺满' : 'Fit'} active={tools.mode !== 'source' && tools.viewport === 'fit'} onClick={() => patch({ mode: 'tree', viewport: 'fit' })}><Maximize2 size={18} /></Tool>
      <Tool label={zh ? '电脑宽度' : 'Desktop width'} active={tools.mode !== 'source' && tools.viewport === 'desktop'} onClick={() => patch({ mode: 'tree', viewport: 'desktop' })}><Monitor size={18} /></Tool>
      <Tool label={zh ? '平板宽度' : 'Tablet width'} active={tools.mode !== 'source' && tools.viewport === 'tablet'} onClick={() => patch({ mode: 'tree', viewport: 'tablet' })}><Tablet size={18} /></Tool>
      <Tool label={zh ? '手机宽度' : 'Phone width'} active={tools.mode !== 'source' && tools.viewport === 'phone'} onClick={() => patch({ mode: 'tree', viewport: 'phone' })}><Smartphone size={18} /></Tool>
      <Tool label={zh ? '源码' : 'Source'} active={tools.mode === 'source'} onClick={() => patch({ mode: tools.mode === 'source' ? 'tree' : 'source' })}><Code2 size={18} /></Tool>
      {tools.mode === 'source' && wrapTool}
    </>
    : kind === 'code' ? wrapTool : null
  const sub = [typeLabel(file.name), formatSize(file.size)].filter(Boolean).join(' · ')
  return createPortal(<div className="fp-backdrop" role="dialog" aria-modal="true" aria-label={label || `${zh ? '预览' : 'Preview'} · ${file.name}`}>
    <header className="fp-bar">
      <div className="fp-file"><span className="fp-file-icon"><KindIcon kind={kind} /></span><div><strong title={file.name}>{file.name}</strong><small>{sub}{meta}</small></div></div>
      {files.length > 1 && <div className="fp-count" aria-live="polite">{index + 1} / {files.length}</div>}
      <div className="fp-tools">
        {viewTools}{viewTools && <span className="fp-sep" aria-hidden="true" />}
        {actions}{actions && <span className="fp-sep" aria-hidden="true" />}
        <button ref={closeButton} type="button" className="fp-tool" aria-label={zh ? '关闭预览' : 'Close preview'} title={zh ? '关闭（Esc）' : 'Close (Esc)'} onClick={close}><X size={18} /></button>
      </div>
    </header>
    <div className={`fp-stage is-${kind}`} key={`${file.key}:${file.rev || ''}`}>{cover ?? <Body file={file} kind={kind} tools={tools} zh={zh} fallback={fallback} />}</div>
    {files.length > 1 && <>
      <button type="button" className="fp-nav is-prev" disabled={!prev} aria-label={zh ? '上一个' : 'Previous'} title={zh ? '上一个（←）' : 'Previous (←)'} onClick={() => setIndex(index - 1)}><ChevronLeft size={22} /></button>
      <button type="button" className="fp-nav is-next" disabled={!next} aria-label={zh ? '下一个' : 'Next'} title={zh ? '下一个（→）' : 'Next (→)'} onClick={() => setIndex(index + 1)}><ChevronRight size={22} /></button>
    </>}
  </div>, document.body)
}
