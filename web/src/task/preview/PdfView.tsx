// PDF viewer built on pdf.js's PDFViewer, following Orca's setup.
// Session wiring ported from Orca (https://github.com/stablyai/orca), MIT License,
// Copyright (c) 2026 Lovecast Inc. See ./ORCA-LICENSE.txt.
// Source: src/renderer/src/components/editor/pdf/pdf-viewer-session.ts and PdfViewer.tsx
// (scroll-position memory, form editing and the custom range transport are left out).
import { useEffect, useRef, useState } from 'react'
import { Minus, Plus, MoveHorizontal } from 'lucide-react'
// legacy 版本带兼容处理：手机 App 的旧浏览器内核（Chromium 113）和 macOS 12 的 WebKit 也能跑。
import * as pdfjsLib from 'pdfjs-dist/legacy/build/pdf.mjs'
import { EventBus, PDFFindController, PDFLinkService, PDFViewer } from 'pdfjs-dist/legacy/web/pdf_viewer.mjs'
import 'pdfjs-dist/legacy/web/pdf_viewer.css'
import { ZOOM_STEP, clamp, isZoomWheel, pinchZoomFactor, stopAtFit } from './zoom'

// 每份文档一个自己的 worker，入口先补旧内核缺的 API（见 ./pdf-worker.ts）。
function createWorker() { return new pdfjsLib.PDFWorker({ port: new Worker(new URL('./pdf-worker.ts', import.meta.url), { type: 'module' }) as unknown as null }) }

const MIN_SCALE = 0.25, MAX_SCALE = 5
const REFIT_SETTLE_MS = 150

type Session = { viewer: PDFViewer; dispose: () => void }

function createSession(container: HTMLDivElement, viewerDiv: HTMLDivElement, doc: pdfjsLib.PDFDocumentProxy, onScale: (scale: number) => void, onPage: (page: number) => void): Session {
  let cancelled = false
  const eventBus = new EventBus()
  const linkService = new PDFLinkService({ eventBus })
  const findController = new PDFFindController({ linkService, eventBus })
  const abort = new AbortController()
  // 文档里的链接只在新窗口打开外部地址，不在预览里跳走。
  linkService.externalLinkTarget = 2
  linkService.externalLinkRel = 'noopener noreferrer nofollow'
  const viewer = new PDFViewer({ container, viewer: viewerDiv, eventBus, linkService, findController, textLayerMode: 1, removePageBorders: true, abortSignal: abort.signal } as ConstructorParameters<typeof PDFViewer>[0])
  linkService.setViewer(viewer)
  const fitScale = () => { const page = viewer.getPageView(viewer.currentPageNumber - 1); return page ? (container.clientWidth / page.width) * page.scale : null }
  const handleScale = (event: { scale: number }) => { if (!cancelled) onScale(event.scale) }
  const handlePage = (event: { pageNumber: number }) => { if (!cancelled) onPage(event.pageNumber) }
  const handleInit = () => { viewer.currentScaleValue = 'page-width' }
  eventBus.on('scalechanging', handleScale)
  eventBus.on('pagechanging', handlePage)
  eventBus.on('pagesinit', handleInit)
  // 触控板捏合 / Ctrl+滚轮：以指针位置为中心缩放，跨过「适合宽度」时停一下。
  container.addEventListener('wheel', event => {
    if (!isZoomWheel(event)) return
    event.preventDefault()
    const previous = viewer.currentScale, fit = fitScale()
    const next = stopAtFit(previous, clamp(previous * pinchZoomFactor(event.deltaY, event.deltaMode), MIN_SCALE, MAX_SCALE), fit)
    if (next === previous) return
    const rect = container.getBoundingClientRect()
    if (next === fit) viewer.currentScaleValue = 'page-width'
    else viewer.currentScale = next
    const growth = next / previous - 1
    container.scrollLeft += (event.clientX - rect.left) * growth
    container.scrollTop += (event.clientY - rect.top) * growth
    viewer.update()
  }, { passive: false, signal: abort.signal })
  // 「适合宽度」只算一次，窗口大小变了要重新适配。
  let refit: ReturnType<typeof setTimeout> | null = null
  const resize = new ResizeObserver(() => {
    if (refit !== null) clearTimeout(refit)
    refit = setTimeout(() => { refit = null; if (container.clientWidth > 0 && viewer.pagesCount > 0 && viewer.currentScaleValue === 'page-width') viewer.currentScaleValue = 'page-width' }, REFIT_SETTLE_MS)
  })
  resize.observe(container, { box: 'border-box' })
  const dispose = () => {
    if (cancelled) return
    cancelled = true
    resize.disconnect(); if (refit !== null) clearTimeout(refit)
    eventBus.off('scalechanging', handleScale); eventBus.off('pagechanging', handlePage); eventBus.off('pagesinit', handleInit)
    try { viewer.setDocument(null as unknown as pdfjsLib.PDFDocumentProxy) } finally { abort.abort() }
  }
  viewer.setDocument(doc); linkService.setDocument(doc); findController.setDocument(doc)
  return { viewer, dispose }
}

// data 是整份 PDF 的字节。pdf.js 打不开（旧环境、文件坏了）时退回系统自带的 PDF 查看。
export function PdfView({ data, title, zh }: { data: ArrayBuffer; title: string; zh: boolean }) {
  const container = useRef<HTMLDivElement>(null), viewerDiv = useRef<HTMLDivElement>(null), session = useRef<Session | null>(null)
  const [scale, setScale] = useState(1), [page, setPage] = useState(1), [pages, setPages] = useState(0), [failed, setFailed] = useState(false)
  useEffect(() => {
    let alive = true
    const worker = createWorker()
    const task = pdfjsLib.getDocument({ data: new Uint8Array(data.slice(0)), worker })
    task.promise.then(doc => {
      if (!alive || !container.current || !viewerDiv.current) return
      setPages(doc.numPages)
      session.current = createSession(container.current, viewerDiv.current, doc, setScale, setPage)
    }).catch(() => { if (alive) setFailed(true) })
    return () => { alive = false; session.current?.dispose(); session.current = null; void task.destroy().finally(() => worker.destroy()) }
  }, [data])
  const fallback = useFallbackURL(failed ? data : null)
  if (failed) return fallback ? <iframe title={title} src={fallback} /> : null
  const step = (direction: 1 | -1) => { const viewer = session.current?.viewer; if (viewer) viewer.currentScale = clamp(direction > 0 ? viewer.currentScale * ZOOM_STEP : viewer.currentScale / ZOOM_STEP, MIN_SCALE, MAX_SCALE) }
  const fit = () => { if (session.current) session.current.viewer.currentScaleValue = 'page-width' }
  return <div className="fp-pdf">
    <div ref={container} className="fp-pdf-scroll" tabIndex={0} aria-label={title}><div ref={viewerDiv} className="pdfViewer" /></div>
    {pages > 0 && <div className="fp-pdf-bar" role="toolbar" aria-label={zh ? 'PDF 工具' : 'PDF tools'}>
      <span className="fp-pdf-page">{page} / {pages}</span>
      <button type="button" aria-label={zh ? '缩小' : 'Zoom out'} title={zh ? '缩小' : 'Zoom out'} disabled={scale <= MIN_SCALE} onClick={() => step(-1)}><Minus size={16} /></button>
      <span className="fp-pdf-scale">{Math.round(scale * 100)}%</span>
      <button type="button" aria-label={zh ? '放大' : 'Zoom in'} title={zh ? '放大' : 'Zoom in'} disabled={scale >= MAX_SCALE} onClick={() => step(1)}><Plus size={16} /></button>
      <button type="button" aria-label={zh ? '适合宽度' : 'Fit width'} title={zh ? '适合宽度' : 'Fit width'} onClick={fit}><MoveHorizontal size={16} /></button>
    </div>}
  </div>
}

function useFallbackURL(data: ArrayBuffer | null) {
  const [url, setURL] = useState('')
  useEffect(() => {
    if (!data) return
    const value = URL.createObjectURL(new Blob([data], { type: 'application/pdf' })); setURL(value)
    return () => URL.revokeObjectURL(value)
  }, [data])
  return url
}
